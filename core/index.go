package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/evictedcucumber/packwiz/internal/fuzzy"
	"github.com/evictedcucumber/packwiz/internal/ui"
	gitignore "github.com/sabhiram/go-gitignore"
	"github.com/spf13/viper"
	"github.com/vbauerster/mpb/v4"
	"github.com/vbauerster/mpb/v4/decor"
	"golang.org/x/term"
)

// Index is a representation of the index.toml file for referencing all the files in a pack.
type Index struct {
	HashFormat string
	Files      IndexFiles
	indexFile  string
	packRoot   string
}

// indexTomlRepresentation is the TOML representation of Index (Files must be converted)
type indexTomlRepresentation struct {
	HashFormat string                       `toml:"hash-format"`
	Files      indexFilesTomlRepresentation `toml:"files"`
}

// LoadIndex attempts to load the index file from a path
func LoadIndex(indexFile string) (Index, error) {
	data, err := os.ReadFile(indexFile)
	if err != nil {
		return Index{}, err
	}
	index, err := ParseIndex(data)
	if err != nil {
		return Index{}, err
	}
	index.indexFile = indexFile
	index.packRoot = filepath.Dir(indexFile)
	return index, nil
}

// ParseIndex parses the contents of an index file that isn't necessarily on disk (e.g. a committed version of it).
// The Index it returns lists its files, but has no location, so it can't resolve them to paths on disk or be written.
func ParseIndex(data []byte) (Index, error) {
	var rep indexTomlRepresentation
	if _, err := toml.Decode(string(data), &rep); err != nil {
		return Index{}, err
	}
	if len(rep.HashFormat) == 0 {
		rep.HashFormat = "sha256"
	}
	files, err := rep.Files.toMemoryRep()
	if err != nil {
		return Index{}, err
	}
	return Index{HashFormat: rep.HashFormat, Files: files}, nil
}

// RemoveFile removes a file from the index, given a file path
func (in *Index) RemoveFile(path string) error {
	relPath, err := in.RelIndexPath(path)
	if err != nil {
		return err
	}
	delete(in.Files, relPath)
	return nil
}

func (in *Index) updateFileHashGiven(path, format, hash string, markAsMetaFile bool) error {
	if in.HashFormat == format {
		format = ""
	}

	relPath, err := in.RelIndexPath(path)
	if err != nil {
		return err
	}
	in.Files.updateFileEntry(relPath, format, hash, markAsMetaFile)
	return nil
}

// updateFile calculates the hash for a given path and updates it in the index
func (in *Index) updateFile(path string) error {
	var hashString string
	if viper.GetBool("no-internal-hashes") {
		hashString = ""
	} else {
		f, err := os.Open(path)
		if err != nil {
			return err
		}

		// Always SHA256, overwriting whatever hash was there.
		h, err := GetHashImpl("sha256")
		if err != nil {
			_ = f.Close()
			return err
		}
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			return err
		}
		err = f.Close()
		if err != nil {
			return err
		}
		hashString = h.HashToString(h.Sum(nil))
	}

	return in.updateFileHashGiven(path, "sha256", hashString, hasMetaExtension(path))
}

// ResolveIndexPath turns a path from the index into a file path on disk. The paths of a loaded index are checked when it
// is read; one that isn't local to the pack (one with ".." in it, say) is still resolved to somewhere inside the pack.
func (in Index) ResolveIndexPath(p string) string {
	return withinRoot(in.packRoot, p)
}

// ResolveIndexPathInPack is ResolveIndexPath for a file that is to be read: it follows symbolic links, and fails
// (wrapping fs.ErrNotExist if the file isn't there) unless what it leads to is inside the pack, as the index can list a
// path whose folder or file is a link to anything on the disk.
func (in Index) ResolveIndexPathInPack(p string) (string, error) {
	root, err := filepath.EvalSymlinks(in.ResolveIndexPath("."))
	if err != nil {
		return "", err
	}
	src, err := filepath.EvalSymlinks(in.ResolveIndexPath(p))
	if err != nil {
		return "", err
	}
	if !isInside(root, src) {
		return "", errors.New("it is a symbolic link to a file outside the pack")
	}
	return src, nil
}

// RelIndexPath turns a file path on disk into a path from the index
func (in Index) RelIndexPath(p string) (string, error) {
	rel, err := filepath.Rel(in.packRoot, p)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// ModListFile is the markdown file that `packwiz list --save` writes by default.
const ModListFile = "MODS.md"

// DocFiles are the pack's README, licence and release history. The index leaves them out, but export includes them.
var DocFiles = []string{"README.md", "LICENSE", "CHANGELOG.md"}

// ServerConfigDir holds the files only the server pack has (such as server.properties); the index leaves it out.
const ServerConfigDir = "serverconfig"

// ServerModListFile is the server's mod list that `packwiz list --save --side server` writes by default, as a
// slash-separated path relative to the pack's folder.
const ServerModListFile = ServerConfigDir + "/" + ModListFile

// ServerPackSuffix ends the name of the zip that `export --server` writes.
const ServerPackSuffix = "-server.zip"

// BisectPackSuffix ends the name of the zip that `export --bisect` writes.
const BisectPackSuffix = "-bisect.zip"

// IgnoreFile is the file in the pack's folder that lists what the index leaves out, in addition to ignoreDefaults. It is
// itself left out of the index.
const IgnoreFile = ".packwizignore"

var ignoreDefaults = []string{
	// Defaults (can be overridden with a negating pattern preceded with !)

	// Exclude Git metadata
	".git/**",
	".gitattributes",
	".gitignore",

	// Exclude macOS metadata
	".DS_Store",

	// Exclude exported Modrinth packs, and server packs (and those for Bisect Hosting)
	"*.mrpack",
	"*" + ServerPackSuffix,
	"*" + BisectPackSuffix,

	// Exclude the files that are only for the server pack (see ServerConfigDir)
	ServerConfigDir + "/",

	// Exclude packwiz binaries, if the user puts them in their pack folder
	"packwiz.exe",
	"/packwiz", // Note: also excludes a packwiz/ directory in the pack folder - you can negate this pattern if you want one

	// Exclude the files that describe the pack (see DocFiles): they are exported with it, but not through the index
	"README.md",
	"LICENSE",
	// Exclude the pack's own release history (see the changelog package)
	"CHANGELOG.md",
	"changelog.toml",
	// Exclude the file that sorts the pack's other files into categories (see FileCategoriesFile)
	FileCategoriesFile,
	// Exclude the list of the pack's mods that packwiz list --save writes
	ModListFile,
	".direnv/**",
	".editorconfig",
	".envrc",
	"flake.lock",
	"flake.nix",
	"lefthook.yml",
}

// readGitignore compiles the default ignore patterns and, if the pack has one, its IgnoreFile
func readGitignore(path string) (*gitignore.GitIgnore, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return gitignore.CompileIgnoreLines(ignoreDefaults...), nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", path, err)
	}

	// (The library drops the carriage return that ends a line of a file with Windows line endings)
	lines := append(slices.Clone(ignoreDefaults), strings.Split(string(data), "\n")...)
	return gitignore.CompileIgnoreLines(lines...), nil
}

// isInside reports whether target is inside the folder root, both being on disk.
func isInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && filepath.IsLocal(rel)
}

// Refresh updates the hashes of all the files in the index, and adds new files to the index, showing its progress and
// anything it has to say on stdout. The bar is drawn only on a terminal: elsewhere its cursor codes are noise.
func (in *Index) Refresh() error {
	var progressContainer *mpb.Progress
	if term.IsTerminal(int(os.Stdout.Fd())) {
		progressContainer = mpb.New()
	} else {
		progressContainer = mpb.New(mpb.WithOutput(io.Discard))
	}
	return in.refresh(progressContainer, func(notice string) { fmt.Println(notice) })
}

// RefreshQuietly is Refresh without the progress bar, returning its notices as plain text.
func (in *Index) RefreshQuietly() (notices []string, err error) {
	err = in.refresh(mpb.New(mpb.WithOutput(io.Discard)), func(notice string) {
		notices = append(notices, ui.Strip(notice))
	})
	return notices, err
}

// refresh is Refresh, showing its progress in progressContainer and giving notify what it has to say
func (in *Index) refresh(progressContainer *mpb.Progress, notify func(notice string)) (err error) {
	var progress *mpb.Bar
	defer func() {
		// Without this a failure leaves the container drawing a bar that never completes
		if progress != nil {
			progress.Abort(true)
			progressContainer.Wait()
		}
	}()

	pathPF, _ := filepath.Abs(viper.GetString("pack-file"))
	pathIndex, _ := filepath.Abs(in.indexFile)

	pathIgnore, _ := filepath.Abs(filepath.Join(in.packRoot, IgnoreFile))
	ignore, err := readGitignore(pathIgnore)
	if err != nil {
		return err
	}

	// Where the pack really is, for telling whether a symbolic link leads out of it
	realRoot, err := filepath.EvalSymlinks(in.packRoot)
	if err != nil {
		return err
	}

	var fileList []string
	err = filepath.WalkDir(in.packRoot, func(path string, info os.DirEntry, err error) error {
		if err != nil {
			// TODO: Handle errors on individual files properly
			return err
		}

		// Never ignore pack root itself (gitignore doesn't allow ignoring the root)
		if path == in.packRoot {
			return nil
		}

		// The patterns are relative to the pack's folder, so what is above it can't match one
		rel, err := filepath.Rel(in.packRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if info.IsDir() {
			// Don't traverse ignored directories (consistent with Git handling of ignored dirs)
			if ignore.MatchesPath(rel) {
				return fs.SkipDir
			}
			// Don't add directories to the file list
			return nil
		}

		// Exit if the files are the same as the pack/index files
		absPath, _ := filepath.Abs(path)
		if absPath == pathPF || absPath == pathIndex || absPath == pathIgnore {
			return nil
		}
		if ignore.MatchesPath(rel) {
			return nil
		}

		// LoadIndex refuses a path like this, so indexing it would make every later command fail
		if !IsLocalSlashPath(rel) {
			notify(ui.Warning.Sprintf("Notice: %s isn't a path the index can hold (a backslash in its name, say), so it isn't in the index", ui.Bold.Sprint(rel)))
			return nil
		}

		// WalkDir doesn't follow symlinks, so a symlink pointing at a directory is reported as a non-directory entry here;
		// it isn't opened as a regular file (which fails with "is a directory") or added to the index. One to a file is
		// only indexed if the file is in the pack, as export reads what it leads to.
		if info.Type()&fs.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return nil
			}
			if stat, err := os.Stat(resolved); err != nil || stat.IsDir() {
				return nil
			}
			if !isInside(realRoot, resolved) {
				notify(ui.Warning.Sprintf("Notice: %s is a symbolic link to a file outside the pack, so it isn't in the index", ui.Bold.Sprint(rel)))
				return nil
			}
		}

		fileList = append(fileList, path)
		return nil
	})
	if err != nil {
		return err
	}

	// A pack with a mod that reads the pack's files from a folder of its own (see ConfigDirResolver) tracks only that
	// folder and its metadata files
	fileList, err = in.keepConfigDirFiles(fileList, notify)
	if err != nil {
		return err
	}

	progress = progressContainer.AddBar(int64(len(fileList)),
		mpb.PrependDecorators(
			decor.Name("Refreshing index..."),
			decor.Percentage(decor.WCSyncSpace),
		),
		mpb.AppendDecorators(
			decor.OnComplete(
				decor.EwmaETA(decor.ET_STYLE_GO, 60), "done",
			),
		),
	)

	for _, v := range fileList {
		start := time.Now()

		err := in.updateFile(v)
		if err != nil {
			return err
		}

		progress.Increment(time.Since(start))
	}
	progress.SetTotal(int64(len(fileList)), true) // If len = 0, we have to manually set complete to true

	for p, file := range in.Files {
		if !file.markedFound() {
			delete(in.Files, p)
		}
	}

	return nil
}

// Write saves the index file
func (in Index) Write() error {
	rep := indexTomlRepresentation{
		HashFormat: in.HashFormat,
		Files:      in.Files.toTomlRep(),
	}

	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(rep); err != nil {
		return err
	}
	// TODO: calculate and provide hash while writing?
	return WriteFileAtomic(in.indexFile, buf.Bytes())
}

// RefreshFileWithHash updates a file in the index, given a file hash and whether it should be marked as metafile or not
func (in *Index) RefreshFileWithHash(path, format, hash string, markAsMetaFile bool) error {
	if viper.GetBool("no-internal-hashes") {
		hash = ""
	}
	return in.updateFileHashGiven(path, format, hash, markAsMetaFile)
}

// SaveMod writes a mod's metadata file and records the file's new hash in the index. The index still has to be written
// afterwards, and the pack's record of its hash brought up to date (see Pack.SaveIndex).
func (in *Index) SaveMod(m *Mod) error {
	format, hash, err := m.Write()
	if err != nil {
		return err
	}
	return in.RefreshFileWithHash(m.GetFilePath(), format, hash, true)
}

// trimMetaExtension removes a mod metadata file's extension (MetaExtension, or the legacy MetaExtensionOld) from a
// file name, leaving it unchanged if it has neither.
func trimMetaExtension(fileName string) string {
	return strings.TrimSuffix(strings.TrimSuffix(fileName, MetaExtension), MetaExtensionOld)
}

// FindMod finds a mod in the index and returns its path and whether it has been found. modName can be the mod's
// slug (the name of its metadata file, without its extension, as this defaults to), that file name with its
// extension, or a path to the metadata file itself - absolute, or relative to the working directory. A slug that
// more than one metadata file has (mods/x.pw.toml and resourcepacks/x.pw.toml) finds none: see FindMods.
func (in Index) FindMod(modName string) (string, bool) {
	paths := in.FindMods(modName)
	if len(paths) != 1 {
		return "", false
	}
	return paths[0], true
}

// FindMods is FindMod that returns every metadata file modName finds, sorted: one, unless modName is a slug that
// several metadata files have. A path to a metadata file finds only that file.
func (in Index) FindMods(modName string) []string {
	modNameTrimmed := trimMetaExtension(modName)
	wantAbs, absErr := filepath.Abs(modName)
	var bySlug []string
	for p, v := range in.Files {
		if !v.IsMetaFile() {
			continue
		}
		resolved := in.ResolveIndexPath(p)
		if absErr == nil {
			if candAbs, err := filepath.Abs(resolved); err == nil && candAbs == wantAbs {
				return []string{resolved}
			}
		}
		_, fileName := path.Split(p)
		if fileTrimmed := trimMetaExtension(fileName); fileTrimmed == modName || fileTrimmed == modNameTrimmed {
			bySlug = append(bySlug, resolved)
		}
	}
	slices.Sort(bySlug)
	return bySlug
}

// ModMatch is a mod that some text fuzzily matches (see Index.SearchMods).
type ModMatch struct {
	// Path is where the mod's metadata file is, as FindMod gives it
	Path string
	// Name is the mod's name, and Slug the name of its metadata file without its extension
	Name, Slug string
	// Score is how well the text matched, which is higher the better
	Score int
}

// SearchMods returns the mods whose name or slug fuzzily matches text, best first (ties: shorter name, then file).
// It is for when FindMod finds nothing.
func (in Index) SearchMods(text string) ([]ModMatch, error) {
	query := fuzzy.Parse(text)
	if query.Empty() {
		return nil, nil
	}
	var matches []ModMatch
	for _, p := range in.getAllMods() {
		mod, err := LoadMod(p)
		if err != nil {
			return nil, fmt.Errorf("failed to read metadata file %s: %w", p, err)
		}
		slug := trimMetaExtension(filepath.Base(p))
		if m, ok := query.Match(mod.Name, slug); ok {
			matches = append(matches, ModMatch{Path: p, Name: mod.Name, Slug: slug, Score: m.Score})
		}
	}
	slices.SortFunc(matches, func(a, b ModMatch) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		if an, bn := len([]rune(a.Name)), len([]rune(b.Name)); an != bn {
			return an - bn
		}
		return strings.Compare(a.Path, b.Path)
	})
	return matches, nil
}

// getAllMods finds paths to every metadata file (Mod) in the index
func (in Index) getAllMods() []string {
	var list []string
	for p, v := range in.Files {
		if v.IsMetaFile() {
			list = append(list, in.ResolveIndexPath(p))
		}
	}
	return list
}

// LoadAllMods reads all metadata files into Mod structs
func (in Index) LoadAllMods() ([]*Mod, error) {
	modPaths := in.getAllMods()
	mods := make([]*Mod, len(modPaths))
	for i, v := range modPaths {
		modData, err := LoadMod(v)
		if err != nil {
			return nil, fmt.Errorf("failed to read metadata file %s: %w", v, err)
		}
		mods[i] = &modData
	}
	return mods, nil
}
