package modrinth

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/evictedcucumber/packwiz/changelog"
	"github.com/evictedcucumber/packwiz/cmdshared"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// ExportOptions say how to export the pack.
type ExportOptions struct {
	// Output is the file to write, or "" for one named after the pack, in the current directory
	Output string
	// Server exports the server pack (see exportServerPack) instead of a .mrpack; RestrictDomains doesn't apply to it
	Server bool
	// Dev puts every mod on both sides, in a .mrpack named with -dev; it can't be combined with Server
	Dev bool
	// Bisect exports a server pack Bisect Hosting can run as it is (see exportBisectPack); it can't be combined with Server or Dev
	Bisect bool
	// Java is the java to install the server with, for Bisect, if it isn't installed yet: "" for the one on the PATH
	Java string
	// RestrictDomains stores files from domains Modrinth doesn't allow in the pack itself, which you must have the right to distribute
	RestrictDomains bool
}

// ExportFile is a file that went into an exported pack.
type ExportFile struct {
	Name string
	// Path is where the file is in the pack: what the launcher downloads it as or, for a file stored in the pack itself, where
	// it is in the archive
	Path string
	// Client and Server say whether it is needed there: "required", "optional" or "unsupported"
	Client, Server string
	Size           uint64
	// Bundled is whether it is stored in the pack itself, rather than left for the launcher to download
	Bundled bool
}

// ExportPromotion is a mod that is only exported for the server, though another needs it on the client.
type ExportPromotion struct {
	Mod, NeededBy string
}

// ExportResult is what exporting the pack made.
type ExportResult struct {
	// Path is the file that was written
	Path string
	// Server is whether it is the server pack rather than a .mrpack
	Server bool
	// Bisect is whether it is the Bisect Hosting pack (Server is set too); Files are still the pack's own
	Bisect bool
	// Instructions, for a Bisect pack, is what to do with it on Bisect Hosting, as a line of plain text
	Instructions string
	// Files are what went into it, in the order of their paths
	Files []ExportFile
	// Promotions are the mods that are only for the server, that a mod on the client needs: 'packwiz validate' says more
	Promotions []ExportPromotion
	// Notices are what was said along the way, such as that a file failed to download, in plain text
	Notices []string
}

// Breakdown is a table of what went into the pack, with what it adds up to, styled as "packwiz modrinth export" prints it.
func (r *ExportResult) Breakdown() string {
	files := make([]exportedFile, len(r.Files))
	for i, f := range r.Files {
		files[i] = exportedFile{name: f.Name, path: f.Path, client: f.Client, server: f.Server, size: f.Size, bundled: f.Bundled}
	}
	return breakdown(files)
}

// exportHooks are the command line's callbacks; the TUI passes none.
type exportHooks struct {
	// disclaimer is called before anything is downloaded if a file is to be stored in the pack itself
	disclaimer func()
	// manual is given the download session before it starts, to deal with files that have to be downloaded by hand: it
	// returns an error if there are any, which fails the export. If it is nil, exporting fails if there are any.
	manual func(core.DownloadSession) error
	// progress is told how many of the files are done
	progress func(done, total int)
}

// outputFile is the file an export is written to. It is made beside the output under another name and only put in the
// output's place by commit, so that an export that fails leaves nothing behind and keeps the pack that was there before.
type outputFile struct {
	*os.File
	path string
}

func createOutput(path string) (*outputFile, error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, fmt.Errorf("Failed to create zip: %s", err.Error())
	}
	return &outputFile{File: f, path: path}, nil
}

// commit closes the file and puts it at the output's path, replacing what was there.
func (o *outputFile) commit() error {
	if err := o.Close(); err != nil {
		return errors.New("Error writing export file: " + err.Error())
	}
	// CreateTemp makes the file private; os.Create would have made it as the umask says
	if err := os.Chmod(o.Name(), 0o644); err != nil {
		return errors.New("Error writing export file: " + err.Error())
	}
	if err := os.Rename(o.Name(), o.path); err != nil {
		return errors.New("Error writing export file: " + err.Error())
	}
	return nil
}

// discard closes and removes the file, if it hasn't been committed.
func (o *outputFile) discard() {
	_ = o.Close()
	_ = os.Remove(o.Name())
}

// exportFailures are the files that couldn't be put in an export, which fails with all of them listed.
type exportFailures []string

// add notes a failure, each line of err (it may be several joined) as one. What it says can come from the pack, so it
// is made printable.
func (f *exportFailures) add(err error) {
	for _, line := range strings.Split(err.Error(), "\n") {
		*f = append(*f, ui.Printable(line))
	}
}

func (f exportFailures) err() error {
	if len(f) == 0 {
		return nil
	}
	return fmt.Errorf("%d %s couldn't be added to the pack:\n  %s", len(f), changelog.Plural(len(f), "file"), strings.Join(f, "\n  "))
}

// checkManualDownloads has the hook deal with the files that have to be downloaded by hand, if there is one, and
// otherwise fails if there are any. 'command' is what the user runs to see them.
func checkManualDownloads(session core.DownloadSession, hooks exportHooks, command string) error {
	if hooks.manual != nil {
		return hooks.manual(session)
	}
	if manual := session.GetManualDownloads(); len(manual) > 0 {
		return fmt.Errorf("%d of the files have to be downloaded by hand, which can't be done here: run '%s' to see which", len(manual), command)
	}
	return nil
}

// Export is "packwiz modrinth export" without printing: it refreshes the index first, and progress (if not nil) is told
// how many files are done.
func Export(options ExportOptions, progress func(done, total int)) (*ExportResult, error) {
	pack, err := core.LoadPack()
	if err != nil {
		return nil, err
	}
	index, err := pack.LoadIndex()
	if err != nil {
		return nil, err
	}
	var result *ExportResult
	var notices []notice.Notice
	notices = notice.Collect(func() {
		if _, err = index.RefreshQuietly(); err != nil {
			return
		}
		if err = pack.SaveIndex(index); err != nil {
			return
		}
		var mods []*core.Mod
		if mods, err = index.LoadAllMods(); err != nil {
			err = fmt.Errorf("Error reading file: %v", err)
			return
		}
		result, err = exportWith(pack, &index, mods, options, exportHooks{progress: progress})
	})
	if err != nil {
		return nil, err
	}
	for _, n := range notices {
		if n.Level != notice.Muted {
			result.Notices = append(result.Notices, n.Text)
		}
	}
	return result, nil
}

// exportWith exports the server pack, the Bisect pack or the .mrpack, whichever options ask for.
func exportWith(pack core.Pack, index *core.Index, mods []*core.Mod, options ExportOptions, hooks exportHooks) (*ExportResult, error) {
	if options.Server && options.Dev {
		return nil, errors.New("a server pack and a dev pack can't be exported together")
	}
	if options.Bisect && (options.Server || options.Dev) {
		return nil, errors.New("a Bisect Hosting pack can't be exported together with a server pack or a dev pack")
	}
	if options.Bisect {
		return exportBisectPack(pack, index, mods, options, hooks)
	}
	if options.Server {
		return exportServerPack(pack, index, mods, options, hooks)
	}
	return exportPack(pack, index, mods, options, hooks)
}

// exportPack writes the .mrpack and returns what went into it.
func exportPack(pack core.Pack, index *core.Index, mods []*core.Mod, options ExportOptions, hooks exportHooks) (result *ExportResult, err error) {
	fileName := options.Output
	if fileName == "" {
		fileName = pack.GetPackName() + ".mrpack"
		if options.Dev {
			fileName = pack.GetPackName() + "-dev.mrpack"
		}
	}
	if options.Dev {
		mods = onBothSides(mods)
	}
	out, err := createOutput(fileName)
	if err != nil {
		return nil, err
	}
	exp := zip.NewWriter(out)
	archive := cmdshared.NewZipArchive(exp)
	// A half-written pack must not be left behind, nor replace a good one
	defer func() {
		if err != nil {
			out.discard()
		}
	}()

	// Add an overrides folder even if there are no files to go in it
	if _, err = exp.Create("overrides/"); err != nil {
		return nil, fmt.Errorf("Failed to add overrides folder: %s", err.Error())
	}

	promotions := sidePromotions(mods)

	restrictDomains := options.RestrictDomains
	if hooks.disclaimer != nil {
		for _, mod := range mods {
			if !canBeIncludedDirectly(mod, restrictDomains) {
				hooks.disclaimer()
				break
			}
		}
	}

	session, err := core.CreateDownloadSession(mods, []string{"sha1", "sha512", "length-bytes"})
	if err != nil {
		return nil, fmt.Errorf("Error retrieving external files: %v", err)
	}
	if err = checkManualDownloads(session, hooks, "packwiz modrinth export"); err != nil {
		return nil, err
	}

	manifestFiles := make([]PackFile, 0)
	var exported []exportedFile
	var failed exportFailures
	done := 0
	// Every download is read, even after one has failed, as each holds a file that has to be closed
	for dl := range session.StartDownloads() {
		done++
		if hooks.progress != nil {
			hooks.progress(done, len(mods))
		}
		if !canBeIncludedDirectly(dl.Mod, restrictDomains) {
			folder := "overrides"
			if dl.Mod.Side == core.ClientSide {
				folder = "client-overrides"
			} else if dl.Mod.Side == core.ServerSide {
				folder = "server-overrides"
			}
			if addErr := cmdshared.AddToZip(dl, archive, folder, index); addErr != nil {
				failed.add(addErr)
				continue
			}
			exported = append(exported, bundledFile(dl, folder, index))
			continue
		}

		// The launcher downloads it, so only what is known of it is needed
		if dl.File != nil {
			_ = dl.File.Close()
		}
		name := fmt.Sprintf("%s (%s)", dl.Mod.Name, dl.Mod.FileName)
		if dl.Error != nil {
			failed.add(fmt.Errorf("Download of %s failed: %w", name, dl.Error))
			continue
		}
		for _, warning := range dl.Warnings {
			notice.Warnf("Warning for %s: %v", ui.Printable(name), warning)
		}

		path, pathErr := index.RelIndexPath(dl.Mod.GetDestFilePath())
		if pathErr == nil && !core.IsLocalSlashPath(path) {
			pathErr = errors.New("it is outside the pack")
		}
		if pathErr != nil {
			failed.add(fmt.Errorf("Error resolving external file %s: %w", name, pathErr))
			continue
		}

		hashes := make(map[string]string)
		hashes["sha1"] = dl.Hashes["sha1"]
		hashes["sha512"] = dl.Hashes["sha512"]
		fileSize, sizeErr := strconv.ParseUint(dl.Hashes["length-bytes"], 10, 64)
		if sizeErr != nil {
			failed.add(fmt.Errorf("Error reading the size of %s: %w", name, sizeErr))
			continue
		}

		clientEnv, serverEnv := exportEnv(dl.Mod.Side, dl.Mod.Option != nil && dl.Mod.Option.Optional)

		// Modrinth URLs must be RFC3986
		u, urlErr := core.ReencodeURL(dl.Mod.Download.URL)
		if urlErr != nil {
			notice.Errorf("Error re-encoding download URL: %s", ui.Printable(urlErr.Error()))
			u = dl.Mod.Download.URL
		}

		manifestFiles = append(manifestFiles, PackFile{
			Path:   path,
			Hashes: hashes,
			Env: &struct {
				Client string `json:"client"`
				Server string `json:"server"`
			}{Client: clientEnv, Server: serverEnv},
			Downloads: []string{u},
			FileSize:  fileSize,
		})

		exported = append(exported, exportedFile{name: dl.Mod.Name, path: path, client: clientEnv, server: serverEnv, size: fileSize})
	}
	// What was downloaded stays in the cache, whatever else went wrong
	if err = session.SaveIndex(); err != nil {
		return nil, fmt.Errorf("Error saving cache index: %v", err)
	}
	if err = failed.err(); err != nil {
		return nil, err
	}
	// sort by `path` property before serialising to ensure reproducibility
	sort.Slice(manifestFiles, func(i, j int) bool {
		return manifestFiles[i].Path < manifestFiles[j].Path
	})

	dependencies := make(map[string]string)
	dependencies["minecraft"], err = pack.GetMCVersion()
	if err != nil {
		return nil, errors.New("Error creating manifest: " + err.Error())
	}
	if neoforgeVersion, ok := pack.Versions["neoforge"]; ok {
		dependencies["neoforge"] = neoforgeVersion
	}

	manifest := Pack{
		FormatVersion: 1,
		Game:          "minecraft",
		VersionID:     pack.Version,
		Name:          pack.Name,
		Summary:       pack.Description,
		Files:         manifestFiles,
		Dependencies:  dependencies,
	}

	if len(pack.Version) == 0 {
		notice.Warnf("Warning: pack.toml version field must not be empty to create a valid Modrinth pack")
	}

	manifestFile, err := exp.Create("modrinth.index.json")
	if err != nil {
		return nil, errors.New("Error creating manifest: " + err.Error())
	}

	w := json.NewEncoder(manifestFile)
	w.SetIndent("", "    ") // Documentation uses 4 spaces
	if err = w.Encode(manifest); err != nil {
		return nil, errors.New("Error writing manifest: " + err.Error())
	}

	if err = cmdshared.AddNonMetafileOverrides(index, archive); err != nil {
		return nil, err
	}
	if err = cmdshared.AddDocOverrides(index, archive); err != nil {
		return nil, err
	}

	if err = exp.Close(); err != nil {
		return nil, errors.New("Error writing export file: " + err.Error())
	}
	if err = out.commit(); err != nil {
		return nil, err
	}

	result = &ExportResult{Path: fileName}
	for _, f := range exported {
		result.Files = append(result.Files, ExportFile{Name: f.name, Path: f.path, Client: f.client, Server: f.server, Size: f.size, Bundled: f.bundled})
	}
	for _, p := range promotions {
		result.Promotions = append(result.Promotions, ExportPromotion{Mod: p.mod.Name, NeededBy: p.neededBy.Name})
	}
	return result, nil
}

// onBothSides returns copies of mods on both sides, for a dev export; the rest of each mod is unchanged.
func onBothSides(mods []*core.Mod) []*core.Mod {
	all := make([]*core.Mod, len(mods))
	for i, mod := range mods {
		c := *mod
		c.Side = core.UniversalSide
		all[i] = &c
	}
	return all
}
