package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/spf13/viper"
)

// Pack stores the modpack metadata, usually in pack.toml
type Pack struct {
	Name        string `toml:"name"`
	Author      string `toml:"author,omitempty"`
	Version     string `toml:"version,omitempty"`
	Description string `toml:"description,omitempty"`
	PackFormat  string `toml:"pack-format"`
	Index       struct {
		// File is stored in forward slash format relative to pack.toml
		File       string `toml:"file"`
		HashFormat string `toml:"hash-format"`
		Hash       string `toml:"hash,omitempty"`
	} `toml:"index"`
	Versions map[string]string                 `toml:"versions"`
	Export   map[string]map[string]interface{} `toml:"export"`
	Options  map[string]interface{}            `toml:"options"`

	// ConfigFiles lists the config files no mod owns, keyed by ConfigOwnerPack or a loader name as in Versions.
	// Entries are written as in Mod.ConfigFiles. An owner with no entries is left out.
	ConfigFiles map[string][]string `toml:"config-files,omitempty"`
}

// ConfigOwnerPack is the owner of the config files that belong to the pack as a whole, rather than to a mod or to its
// mod loader (see Pack.ConfigFiles): options.txt, for one.
const ConfigOwnerPack = "pack"

// LoaderName is how a mod loader is written for people, given its name as it is in a pack's versions.
func LoaderName(loader string) string {
	if loader == "neoforge" {
		return "NeoForge"
	}
	return loader
}

// ConfigOwners lists who can own config files that no mod does (see Pack.ConfigFiles): the pack, then each mod loader it
// has.
func (pack Pack) ConfigOwners() []string {
	return append([]string{ConfigOwnerPack}, pack.GetLoaders()...)
}

// IsConfigOwner reports whether owner is one that can own config files in this pack: the pack itself, or a mod loader
// that it has.
func (pack Pack) IsConfigOwner(owner string) bool {
	return slices.Contains(pack.ConfigOwners(), owner)
}

// ConfigOwnerName is how an owner of config files is written for people: "Pack", the name of a loader, or an owner
// that isn't one of these as it is written in the pack (see IsConfigOwner).
func (pack Pack) ConfigOwnerName(owner string) string {
	if owner == ConfigOwnerPack {
		return "Pack"
	}
	return LoaderName(owner)
}

// ClaimConfigFile adds path to what owner's config files are, and reports whether it did: false if it was there, or is
// empty.
func (pack *Pack) ClaimConfigFile(owner, path string) bool {
	entries, added := claimEntry(pack.ConfigFiles[owner], path)
	if !added {
		return false
	}
	if pack.ConfigFiles == nil {
		pack.ConfigFiles = make(map[string][]string)
	}
	pack.ConfigFiles[owner] = entries
	return true
}

// UnclaimConfigFile takes path out of owner's config files, however many times it is there, and reports whether it was
// there. An owner left with none is taken out, so pack.toml doesn't keep an empty list for it.
func (pack *Pack) UnclaimConfigFile(owner, path string) bool {
	entries, removed := unclaimEntry(pack.ConfigFiles[owner], path)
	if !removed {
		return false
	}
	if len(entries) == 0 {
		delete(pack.ConfigFiles, owner)
	} else {
		pack.ConfigFiles[owner] = entries
	}
	return true
}

// CurrentPackFormat identifies packs made by this fork; it differs from upstream's, so the two are incompatible.
const CurrentPackFormat = "evictedcucumber-packwiz:1.0.0"

// packOptions are the keys of a pack's [options] that LoadPack merges into viper: the ones that describe the pack. A
// pack comes from a repository that may not be trusted, and what is merged outranks flags' defaults, so every other key
// (such as pack-file, cache.directory or modrinth.export.java, which would make packwiz overwrite files or run
// programs) is ignored.
var packOptions = []string{
	// Minecraft versions, besides the pack's own, that a mod may be for (see Pack.GetSupportedMCVersions)
	"acceptable-game-versions",
	// The folder in the pack that datapacks go in
	"datapack-folder",
	// Whether the index and pack leave out the hashes of their files
	"no-internal-hashes",
	// The least stable release type of mods that are added (see Pack.GetReleaseType)
	"release-type",
}

// LoadPack also merges the pack's options (see packOptions) into viper.
func LoadPack() (Pack, error) {
	data, err := os.ReadFile(viper.GetString("pack-file"))
	if err != nil {
		return Pack{}, err
	}
	modpack, err := ParsePack(data)
	if err != nil {
		return Pack{}, err
	}

	if modpack.PackFormat != CurrentPackFormat {
		return Pack{}, fmt.Errorf("pack-format field %q is not supported; this pack must be created with this fork of packwiz (expected %q)", modpack.PackFormat, CurrentPackFormat)
	}
	if err := checkIndexFile(modpack.Index.File); err != nil {
		return Pack{}, err
	}

	if err := mergePackOptions(modpack.Options); err != nil {
		return Pack{}, err
	}
	return modpack, nil
}

// isPackFolder reports whether an option's value is a folder inside the pack, written with forward slashes, or empty.
func isPackFolder(value interface{}) bool {
	folder, ok := value.(string)
	return ok && (folder == "" || IsLocalSlashPath(folder))
}

// mergePackOptions merges the options in packOptions into viper, and warns of the others, which it leaves out.
func mergePackOptions(options map[string]interface{}) error {
	allowed := make(map[string]interface{})
	for _, key := range slices.Sorted(maps.Keys(options)) {
		// Viper's keys are not case sensitive
		name := strings.ToLower(key)
		switch {
		case !slices.Contains(packOptions, name):
			notice.Warnf("Ignoring option %q in pack.toml: only %s can be set there", key, strings.Join(packOptions, ", "))
		case name == "datapack-folder" && !isPackFolder(options[key]):
			notice.Warnf("Ignoring option %q in pack.toml: %v is not a folder in the pack", key, options[key])
		default:
			allowed[name] = options[key]
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	return viper.MergeConfigMap(allowed)
}

// ParsePack parses the contents of a pack file that isn't necessarily the one in use (e.g. a committed version of it).
// Unlike LoadPack it doesn't check the pack's format, and doesn't merge its options into the global configuration.
func ParsePack(data []byte) (Pack, error) {
	var modpack Pack
	if _, err := toml.Decode(string(data), &modpack); err != nil {
		return Pack{}, err
	}
	if len(modpack.Index.File) == 0 {
		modpack.Index.File = "index.toml"
	}
	return modpack, nil
}

// checkIndexFile checks that the index file a pack names, as written in pack.toml, is a path inside the pack's folder.
func checkIndexFile(file string) error {
	if !IsLocalSlashPath(file) {
		return fmt.Errorf("the index file %q must be a path inside the pack's folder, written with forward slashes and without \"..\"", file)
	}
	return nil
}

// IndexPath is where the pack's index file is: Index.File, which is relative to pack.toml, resolved against the pack's
// folder. Everything that reads or writes the index goes through it.
func (pack Pack) IndexPath() (string, error) {
	if err := checkIndexFile(pack.Index.File); err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(viper.GetString("pack-file")), filepath.FromSlash(pack.Index.File)), nil
}

// LoadIndex attempts to load the index file of this modpack
func (pack Pack) LoadIndex() (Index, error) {
	indexFile, err := pack.IndexPath()
	if err != nil {
		return Index{}, err
	}
	return LoadIndex(indexFile)
}

// UpdateIndexHash recalculates the hash of the index file of this modpack
func (pack *Pack) UpdateIndexHash() error {
	if viper.GetBool("no-internal-hashes") {
		pack.Index.HashFormat = "sha256"
		pack.Index.Hash = ""
		return nil
	}

	indexFile, err := pack.IndexPath()
	if err != nil {
		return err
	}
	f, err := os.Open(indexFile)
	if err != nil {
		return err
	}

	// Always SHA256, replacing whatever hash was there.
	h, err := GetHashImpl("sha256")
	if err != nil {
		_ = f.Close()
		return err
	}
	if _, err := io.Copy(h, f); err != nil {
		_ = f.Close()
		return err
	}
	hashString := h.HashToString(h.Sum(nil))

	pack.Index.HashFormat = "sha256"
	pack.Index.Hash = hashString
	return f.Close()
}

// SaveIndex writes the index, brings the pack's record of the index's hash up to date and writes the pack: everything
// that has to follow a change to the index.
func (pack *Pack) SaveIndex(index Index) error {
	if err := index.Write(); err != nil {
		return err
	}
	if err := pack.UpdateIndexHash(); err != nil {
		return err
	}
	return pack.Write()
}

// Write saves the pack file
func (pack Pack) Write() error {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(pack); err != nil {
		return err
	}
	return WriteFileAtomic(viper.GetString("pack-file"), buf.Bytes())
}

// GetMCVersion gets the version of Minecraft this pack uses, if it has been correctly specified
func (pack Pack) GetMCVersion() (string, error) {
	mcVersion, ok := pack.Versions["minecraft"]
	if !ok {
		return "", errors.New("no minecraft version specified in modpack")
	}
	return mcVersion, nil
}

// GetSupportedMCVersions gets the versions of Minecraft this pack allows in downloaded mods, ordered by preference (highest = most desirable)
func (pack Pack) GetSupportedMCVersions() ([]string, error) {
	mcVersion, ok := pack.Versions["minecraft"]
	if !ok {
		return nil, errors.New("no minecraft version specified in modpack")
	}
	allVersions := append(append([]string(nil), viper.GetStringSlice("acceptable-game-versions")...), mcVersion)
	// Deduplicate values
	allVersionsDeduped := []string(nil)
	for i, v := range allVersions {
		// If another copy of this value exists past this point in the array, don't insert
		// (i.e. prefer a later copy over an earlier copy, so the main version is last)
		if !slices.Contains(allVersions[i+1:], v) {
			allVersionsDeduped = append(allVersionsDeduped, v)
		}
	}
	return allVersionsDeduped, nil
}

// GetReleaseType gets the minimum acceptable release type for this pack (release, beta or alpha),
// defaulting to "release" if not configured
func (pack Pack) GetReleaseType() string {
	releaseType := viper.GetString("release-type")
	if !IsValidReleaseType(releaseType) {
		return ReleaseTypeRelease
	}
	return releaseType
}

// GetPackName is the name that files exported from the pack start with: its name and version, as a file name can be (a
// pack's name could otherwise put the file in another folder).
func (pack Pack) GetPackName() string {
	name := pack.Name
	if name == "" {
		return "export"
	}
	if pack.Version != "" {
		name += "-" + pack.Version
	}
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, name)
}

func (pack Pack) GetLoaders() (loaders []string) {
	if _, hasNeoForge := pack.Versions["neoforge"]; hasNeoForge {
		loaders = append(loaders, "neoforge")
	}
	return
}
