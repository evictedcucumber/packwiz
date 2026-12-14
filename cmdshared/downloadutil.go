package cmdshared

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// ListManualDownloads says which files have to be downloaded by hand and where to put them, and returns an error if
// there are any, for the export to fail with.
func ListManualDownloads(session core.DownloadSession) error {
	manualDownloads := session.GetManualDownloads()
	if len(manualDownloads) == 0 {
		return nil
	}
	ui.Warning.Printf("Found %v manual downloads; these mods are unable to be downloaded by packwiz (due to API limitations) and must be manually downloaded:\n",
		len(manualDownloads))
	for _, dl := range manualDownloads {
		fmt.Printf("%s %s from %s\n", ui.Bold.Sprint(ui.Printable(dl.Name)), ui.Muted.Sprintf("(%s)", ui.Printable(dl.FileName)), ui.Info.Sprint(ui.Printable(dl.URL)))
	}
	cacheDir, err := core.GetPackwizCache()
	if err != nil {
		return fmt.Errorf("Error locating cache folder: %w", err)
	}
	ui.Warning.Printf("Once you have done so, place these files in %s and re-run this command.\n",
		filepath.Join(cacheDir, core.DownloadCacheImportFolder))
	return fmt.Errorf("%d files have to be downloaded by hand", len(manualDownloads))
}

// AddToZip puts a downloaded file in the archive, in dir ("" for its top) at its path in the pack, and closes it,
// whatever happens. Warnings about the download it says through notice; if the file doesn't go in it returns why.
func AddToZip(dl core.CompletedDownload, exp Archive, dir string, index *core.Index) error {
	name := fmt.Sprintf("%s (%s)", ui.Printable(dl.Mod.Name), ui.Printable(dl.Mod.FileName))
	if dl.Error != nil {
		if dl.File != nil {
			_ = dl.File.Close()
		}
		return fmt.Errorf("Download of %s failed: %w", name, dl.Error)
	}
	if dl.File == nil {
		return fmt.Errorf("Download of %s failed: no file", name)
	}
	for _, warning := range dl.Warnings {
		notice.Warnf("Warning for %s: %v", name, warning)
	}

	p, err := index.RelIndexPath(dl.Mod.GetDestFilePath())
	if err != nil {
		_ = dl.File.Close()
		return fmt.Errorf("Error resolving external file %s: %w", name, err)
	}
	err = exp.Add(path.Join(dir, p), dl.File)
	closeErr := dl.File.Close()
	if err != nil {
		return fmt.Errorf("Error copying file %s: %w", ui.Printable(p), err)
	}
	if closeErr != nil {
		return fmt.Errorf("Error closing file %s: %w", ui.Printable(p), closeErr)
	}
	return nil
}

// AddNonMetafileOverrides saves all non-metadata files into an overrides folder in the archive.
func AddNonMetafileOverrides(index *core.Index, exp Archive) error {
	return AddNonMetafiles(index, exp, "overrides", nil)
}

// AddNonMetafiles saves the index's non-metadata files into dir in the archive ("" for its top), in path order, leaving
// out those for which skip (if non-nil) returns true. It goes on past a file that can't be added, and returns what went
// wrong with each.
func AddNonMetafiles(index *core.Index, exp Archive, dir string, skip func(p string) bool) error {
	var errs []error
	for _, p := range slices.Sorted(maps.Keys(index.Files)) {
		if index.Files[p].IsMetaFile() || (skip != nil && skip(p)) {
			continue
		}
		if err := addPackFile(index, exp, p, path.Join(dir, p)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// addPackFile copies the pack's file p into the archive as name. A symbolic link is followed only to a regular file
// inside the pack: the index can list a path whose folder or file is a link to anything on the disk, and exporting it
// would put that in the pack.
func addPackFile(index *core.Index, exp Archive, p, name string) error {
	src, err := index.ResolveIndexPathInPack(p)
	if err != nil {
		return fmt.Errorf("Error reading file %s: %w", ui.Printable(p), err)
	}
	if info, err := os.Stat(src); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("Error reading file %s: it isn't a regular file", ui.Printable(p))
	}
	return AddFile(exp, src, name)
}

// AddFile copies the file at src on disk into the archive as name.
func AddFile(exp Archive, src, name string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("Error reading file %s: %w", ui.Printable(name), err)
	}
	defer func() { _ = in.Close() }()
	if err = exp.Add(name, in); err != nil {
		return fmt.Errorf("Error copying file %s: %w", ui.Printable(name), err)
	}
	return nil
}

// AddDocOverrides saves whichever of core.DocFiles exist into overrides/ in the archive (the index doesn't list them).
// Missing ones are not an error.
func AddDocOverrides(index *core.Index, exp Archive) error {
	return AddDocs(index, exp, "overrides", nil)
}

// AddDocs is AddDocOverrides into dir in the archive ("" for its top), leaving out those for which skip (if non-nil)
// returns true. It goes on past a file that can't be added, and returns what went wrong with each.
func AddDocs(index *core.Index, exp Archive, dir string, skip func(name string) bool) error {
	var errs []error
	for _, name := range core.DocFiles {
		if skip != nil && skip(name) {
			continue
		}
		// Lstat, so that a link that leads nowhere is reported (by addPackFile) rather than taken for a missing file
		info, err := os.Lstat(index.ResolveIndexPath(name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("Error reading file %s: %w", ui.Printable(name), err))
			continue
		}
		if info.IsDir() {
			continue
		}
		if err := addPackFile(index, exp, name, path.Join(dir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func PrintDisclaimer() {
	ui.Warning.Println("Disclaimer: you are responsible for ensuring you comply with ALL the licenses, or obtain appropriate permissions, for the files stored in the pack, which are listed below with paths in overrides/, client-overrides/ or server-overrides/")
	ui.Warning.Println("packwiz is currently unable to match metadata between mod sites - if any of these are available from Modrinth you should change them to use Modrinth metadata (e.g. by re-adding them using the mr commands)")
	fmt.Println()
}
