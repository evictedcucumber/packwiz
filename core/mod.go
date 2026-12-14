package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// Mod stores metadata about a mod. This is written to a TOML file for each mod.
type Mod struct {
	metaFile string // path of the metadata file, which also identifies the mod
	Name     string `toml:"name"`
	FileName string `toml:"filename"`
	// Version is the human-readable version of the installed file (e.g. "0.5.8+mc1.21"), as reported by its source.
	// This is metadata for reporting purposes (e.g. changelogs) only; updaters identify versions by their own IDs.
	Version  string      `toml:"version,omitempty"`
	Side     string      `toml:"side,omitempty"`
	Pin      bool        `toml:"pin,omitempty"`
	Download ModDownload `toml:"download"`
	// Update is a map of map of stuff, so you can store arbitrary values on string keys to define updating
	Update     map[string]map[string]interface{} `toml:"update"`
	updateData map[string]interface{}

	Option *ModOption `toml:"option,omitempty"`

	// Dependencies lists the other projects this mod depends on, as last reported by its source.
	// This is metadata for reporting/cross-referencing purposes; it is not used to resolve installs. The Modrinth source
	// also uses it to put a server-only mod on both sides when a mod on the client requires it.
	Dependencies []ModDependency `toml:"dependencies,omitempty"`

	// AddedAsDependency marks a mod added only because another mod needs it. It is informational and doesn't affect install or update.
	AddedAsDependency bool `toml:"added-as-dependency,omitempty"`

	// ConfigFiles lists the config files this mod owns, as paths relative to the pack with forward slashes.
	// An entry ending in "/" claims everything under it. nil means none were ever recorded; an empty list is
	// kept so the file shows the field to fill in. It is a pointer so the empty list is still written as
	// "config-files = []".
	ConfigFiles *[]string `toml:"config-files,omitempty"`
}

// ConfigEntries returns ConfigFiles, or nil if it is unset.
func (m *Mod) ConfigEntries() []string {
	if m.ConfigFiles == nil {
		return nil
	}
	return *m.ConfigFiles
}

// EnsureConfigFiles gives m an empty ConfigFiles if it doesn't have one yet, so its file shows the field is there to
// fill in. It leaves an existing ConfigFiles, even an empty one, as it is.
func (m *Mod) EnsureConfigFiles() {
	if m.ConfigFiles == nil {
		m.ConfigFiles = &[]string{}
	}
}

// ClaimConfigFile adds path to m's ConfigFiles, allocating it first if m doesn't have one yet. It reports whether it
// added path: false if m's ConfigFiles already had it, or path is empty.
func (m *Mod) ClaimConfigFile(path string) bool {
	m.EnsureConfigFiles()
	var added bool
	*m.ConfigFiles, added = claimEntry(*m.ConfigFiles, path)
	return added
}

// UnclaimConfigFile takes path out of m's ConfigFiles, however many times it is there. It reports whether it removed
// anything: false if m didn't have path. An emptied ConfigFiles is left empty rather than nil, so the field stays there
// to fill in.
func (m *Mod) UnclaimConfigFile(path string) bool {
	if m.ConfigFiles == nil {
		return false
	}
	var removed bool
	*m.ConfigFiles, removed = unclaimEntry(*m.ConfigFiles, path)
	return removed
}

// ModDependency represents another project that this mod depends on, as reported by its source.
// ID is meaningful in the context of whichever updater manages this mod (e.g. a Modrinth project ID).
type ModDependency struct {
	ID string `toml:"id"`
	// Type is the kind of dependency, e.g. "required" or "optional" (values are source-defined)
	Type string `toml:"type"`
}

const (
	// ModeURL downloads the file from ModDownload.URL.
	ModeURL string = "url"
)

// ModDownload specifies how to download the mod file
type ModDownload struct {
	URL        string `toml:"url,omitempty"`
	HashFormat string `toml:"hash-format"`
	Hash       string `toml:"hash"`
	// Mode defaults to ModeURL (i.e. use URL when omitted or empty)
	Mode string `toml:"mode,omitempty"`
}

// ModOption specifies optional metadata for this mod file
type ModOption struct {
	Optional    bool   `toml:"optional"`
	Description string `toml:"description,omitempty"`
	Default     bool   `toml:"default,omitempty"`
}

// The four possible values of Side (the side that the mod is on) are "server", "client", "both", and "" (equivalent to "both")
const (
	ServerSide    = "server"
	ClientSide    = "client"
	UniversalSide = "both"
	EmptySide     = ""
)

// LoadMod attempts to load a mod file from a path
func LoadMod(modFile string) (Mod, error) {
	data, err := os.ReadFile(modFile)
	if err != nil {
		return Mod{}, err
	}
	mod, err := DecodeMod(data)
	if err != nil {
		return mod, err
	}
	mod.metaFile = modFile
	return mod, nil
}

// DecodeMod parses the contents of a mod file that isn't necessarily on disk (e.g. a committed version of it).
// The Mod it returns has no file path, so it can't be written or resolve its destination file.
func DecodeMod(data []byte) (Mod, error) {
	var mod Mod
	if _, err := toml.Decode(string(data), &mod); err != nil {
		return Mod{}, err
	}
	if mod.FileName != "" && !IsLocalSlashPath(mod.FileName) {
		return Mod{}, fmt.Errorf("filename %q is not a path inside the mod's folder: it must be written with forward slashes and without \"..\"", mod.FileName)
	}
	mod.updateData = make(map[string]interface{})
	// Parse each updater's data with its own Updater
	for k, v := range mod.Update {
		updater, ok := Updaters[k]
		if ok {
			updateData, err := updater.ParseUpdate(v)
			if err != nil {
				return mod, err
			}
			mod.updateData[k] = updateData
		} else {
			return mod, errors.New("Update plugin " + k + " not found!")
		}
	}
	return mod, nil
}

// SetMetaPath sets the file path of a metadata file
func (m *Mod) SetMetaPath(metaFile string) string {
	m.metaFile = metaFile
	return m.metaFile
}

// Write saves the mod file, returning a hash format and the value of the hash of the saved file
func (m Mod) Write() (string, string, error) {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(m); err != nil {
		return "sha256", "", err
	}

	h, err := GetHashImpl("sha256")
	if err != nil {
		return "", "", err
	}
	_, _ = h.Write(buf.Bytes())
	hashString := h.HashToString(h.Sum(nil))

	if err := os.MkdirAll(filepath.Dir(m.metaFile), os.ModePerm); err != nil {
		return "sha256", "", err
	}
	return "sha256", hashString, WriteFileAtomic(m.metaFile, buf.Bytes())
}

// GetParsedUpdateData can be used to retrieve updater-specific information after parsing a mod file
func (m Mod) GetParsedUpdateData(updaterName string) (interface{}, bool) {
	upd, ok := m.updateData[updaterName]
	return upd, ok
}

// DisplayVersion returns the version to show for this mod in reports: its Version, falling back to its FileName
// for metadata written before Version was recorded (the file name usually embeds the version).
func (m Mod) DisplayVersion() string {
	if m.Version != "" {
		return m.Version
	}
	return m.FileName
}

// GetFilePath returns the path of the mod's metadata file.
func (m Mod) GetFilePath() string {
	return m.metaFile
}

// GetDestFilePath returns the path of the destination file of the mod, which is in the folder of its metadata file
// whatever FileName is (see DecodeMod)
func (m Mod) GetDestFilePath() string {
	return withinRoot(filepath.Dir(m.metaFile), m.FileName)
}

var slugifyRegex1 = regexp.MustCompile(`\(.*\)`)
var slugifyRegex2 = regexp.MustCompile(` - .+`)
var slugifyRegex3 = regexp.MustCompile(`[^a-z\d]`)
var slugifyRegex4 = regexp.MustCompile(`-+`)
var slugifyRegex5 = regexp.MustCompile(`^-|-$`)

func SlugifyName(name string) string {
	lower := strings.ToLower(name)
	noBrackets := slugifyRegex1.ReplaceAllString(lower, "")
	noSuffix := slugifyRegex2.ReplaceAllString(noBrackets, "")
	limitedChars := slugifyRegex3.ReplaceAllString(noSuffix, "-")
	noDuplicateDashes := slugifyRegex4.ReplaceAllString(limitedChars, "-")
	noLeadingTrailingDashes := slugifyRegex5.ReplaceAllString(noDuplicateDashes, "")
	return noLeadingTrailingDashes
}
