package changelog

import (
	"bytes"
	"errors"
	"io/fs"

	"github.com/BurntSushi/toml"

	"github.com/evictedcucumber/packwiz/core"
)

const (
	// HistoryFile is the machine-readable release history; MarkdownFile is rendered from it. Both are in core's
	// ignoreDefaults, so neither is shipped with the pack.
	HistoryFile = "changelog.toml"
	// MarkdownFile is the human-readable changelog.
	MarkdownFile = "CHANGELOG.md"
)

// Release is one entry in a pack's release history.
type Release struct {
	Version string `toml:"version"`
	// Date is the day of the release, as YYYY-MM-DD
	Date string `toml:"date"`
	// Bump is how far this release raised the version; BumpNone for the first release, which has nothing to bump from
	Bump Bump `toml:"bump"`
	// Commit is the commit the release was made at. The next release covers the commits made after it.
	Commit  string   `toml:"commit,omitempty"`
	Changes []Change `toml:"change"`
}

// IsInitial reports whether this was the pack's first release, which has nothing to bump from.
func (r Release) IsInitial() bool {
	return r.Bump == BumpNone
}

// History is the contents of the history file.
type History struct {
	// Releases are in the order they were made, oldest first
	Releases []Release `toml:"release"`
	// Snapshot is the pack as of the latest release, if that release was made without a repository. With one, the next
	// release reads the log from the commit the release was made at, but without one there is nothing to say what has
	// changed since other than the pack itself, so it is compared against this.
	Snapshot *Snapshot `toml:"snapshot,omitempty"`
}

// Latest returns the most recent release, if there has been one.
func (h History) Latest() (Release, bool) {
	if len(h.Releases) == 0 {
		return Release{}, false
	}
	return h.Releases[len(h.Releases)-1], true
}

// UpgradeVersions replaces versions recorded as a file name with the current version, for mods still on that file, and
// returns how many release lines changed.
func (h *History) UpgradeVersions(current Snapshot) int {
	upgraded := 0
	for i := range h.Releases {
		changes := h.Releases[i].Changes
		for j := range changes {
			c := &changes[j]
			cur, ok := currentMod(current, *c)
			if !ok || !c.IsMod() || !knownVersion(cur) || c.To != cur.File {
				continue
			}
			c.To = cur.Version
			upgraded++
		}
	}
	if h.Snapshot != nil {
		for path, old := range h.Snapshot.Mods {
			cur, ok := current.Mods[path]
			if !ok || !knownVersion(cur) || old.Version != cur.File {
				continue
			}
			old.Version = cur.Version
			h.Snapshot.Mods[path] = old
		}
	}
	return upgraded
}

// currentMod finds the mod a change is for: by its path, or, for a change read from the log, which has none, by its
// name if only one mod has it.
func currentMod(current Snapshot, c Change) (SnapshotMod, bool) {
	if c.Path != "" {
		m, ok := current.Mods[c.Path]
		return m, ok
	}
	var found SnapshotMod
	n := 0
	for _, m := range current.Mods {
		if m.Name == c.Name {
			found = m
			n++
		}
	}
	return found, n == 1
}

// knownVersion reports whether a mod in a snapshot has a real version, rather than being described by its file name.
func knownVersion(m SnapshotMod) bool {
	return m.File != "" && m.Version != m.File
}

// LoadHistory reads the history file. A file that doesn't exist yet isn't an error: it is a pack with no releases.
func LoadHistory(path string) (History, error) {
	var h History
	if _, err := toml.DecodeFile(path, &h); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return History{}, nil
		}
		return History{}, err
	}
	return h, nil
}

// Write saves the history file.
func (h History) Write(path string) error {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	// Disable indentation
	enc.Indent = ""
	if err := enc.Encode(h); err != nil {
		return err
	}
	return core.WriteFileAtomic(path, buf.Bytes())
}
