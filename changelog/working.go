package changelog

import (
	"fmt"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
)

// Working is the pack as it is on disk now.
type Working struct {
	Pack  core.Pack
	Index core.Index
	// Versions are the versions found for mods that don't record one, by path relative to the index. Nothing has been
	// written, so a command that saves the pack should save these too, with Index.RecordVersions.
	Versions map[string]string
}

// LoadWorking loads the pack and index, refreshed in memory, and looks up the versions of mods that don't record one
// (needs the network for Modrinth). If strict is false, a failed lookup is only a warning and the mods are shown by file
// name.
func LoadWorking(strict bool) (Working, error) {
	pack, err := core.LoadPack()
	if err != nil {
		return Working{}, err
	}
	index, err := pack.LoadIndex()
	if err != nil {
		return Working{}, err
	}
	if err := refreshIndex(&index); err != nil {
		return Working{}, err
	}

	versions, err := index.ResolveMissingVersions()
	if err != nil {
		if strict {
			return Working{}, fmt.Errorf("couldn't look up the versions of mods that don't record one: %w", err)
		}
		notice.Warnf("Warning: couldn't look up the versions of mods that don't record one (%v); they are shown by file name.", err)
	}
	return Working{pack, index, versions}, nil
}

// refreshIndex refreshes the index, passing what it finds on as notices when the terminal isn't ours (see notice.Collecting).
func refreshIndex(index *core.Index) error {
	if !notice.Collecting() {
		return index.Refresh()
	}
	notices, err := index.RefreshQuietly()
	for _, n := range notices {
		notice.Infof("%s", n)
	}
	return err
}

// Snapshot describes the pack as it is, with the versions that were looked up.
func (w Working) Snapshot() (Snapshot, error) {
	return TakeSnapshot(w.Index, w.Versions)
}
