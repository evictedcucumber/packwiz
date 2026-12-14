package modrinth

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	modrinthApi "github.com/evictedcucumber/packwiz/modrinth/api"
	"github.com/go-viper/mapstructure/v2"
)

type mrUpdateData struct {
	// TODO(format): change to "project-id"
	ProjectID string `mapstructure:"mod-id"`
	// TODO(format): change to "version-id"
	InstalledVersion string `mapstructure:"version"`
	// ReleaseType overrides the pack's default release type for this mod. Empty means "use the pack default"
	ReleaseType string `mapstructure:"release-type,omitempty"`
}

func (u mrUpdateData) ToMap() (map[string]interface{}, error) {
	newMap := make(map[string]interface{})
	err := mapstructure.Decode(u, &newMap)
	return newMap, err
}

type mrUpdater struct{}

var _ core.VersionResolver = mrUpdater{}

// versionLookupBatchSize is how many versions go in one request URL.
const versionLookupBatchSize = 100

func (u mrUpdater) ParseUpdate(updateUnparsed map[string]interface{}) (interface{}, error) {
	var updateData mrUpdateData
	err := mapstructure.Decode(updateUnparsed, &updateData)
	return updateData, err
}

type cachedStateStore struct {
	ProjectID string
	Version   *modrinthApi.Version
}

func (u mrUpdater) CheckUpdate(mods []*core.Mod, pack core.Pack) ([]core.UpdateCheck, error) {
	results := make([]core.UpdateCheck, len(mods))

	// Not from mods, which can be just the one being updated
	acceptFabric, err := packRunsFabricMods(pack)
	if err != nil {
		return nil, fmt.Errorf("failed to read what the pack has added: %w", err)
	}

	for i, mod := range mods {
		rawData, ok := mod.GetParsedUpdateData("modrinth")
		if !ok {
			results[i] = core.UpdateCheck{Error: errors.New("failed to parse update metadata")}
			continue
		}

		data := rawData.(mrUpdateData)

		newVersion, err := getLatestVersion(data.ProjectID, mod.Name, pack, data.ReleaseType, acceptFabric)
		if err != nil {
			results[i] = core.UpdateCheck{Error: fmt.Errorf("failed to get latest version: %w", err)}
			continue
		}
		if err := checkVersion(newVersion); err != nil {
			results[i] = core.UpdateCheck{Error: fmt.Errorf("failed to get latest version: %w", err)}
			continue
		}

		if *newVersion.ID == data.InstalledVersion {
			results[i] = core.UpdateCheck{UpdateAvailable: false}
			continue
		}

		newFile := chooseFile(newVersion, "")
		if err := checkFile(newFile); err != nil {
			results[i] = core.UpdateCheck{Error: err}
			continue
		}

		results[i] = core.UpdateCheck{
			UpdateAvailable: true,
			UpdateString:    ui.Printable(mod.FileName + " -> " + *newFile.Filename),
			CachedState:     cachedStateStore{data.ProjectID, newVersion},
		}
	}

	return results, nil
}

func (u mrUpdater) DoUpdate(mods []*core.Mod, cachedState []interface{}) error {
	for i, mod := range mods {
		modState, ok := cachedState[i].(cachedStateStore)
		if !ok || checkVersion(modState.Version) != nil {
			return errors.New("the update of " + mod.Name + " has no version to update to")
		}
		version := modState.Version
		file := chooseFile(version, "")

		if err := applyVersion(mod, version, file); err != nil {
			return err
		}
	}

	return nil
}

// applyVersion points a mod at file, one of the files of version, recording where to download it from and which
// version it is. The rest of the mod (its name, side, pin, and so on) is left as it was.
func applyVersion(mod *core.Mod, version *modrinthApi.Version, file *modrinthApi.File) error {
	if err := checkVersion(version); err != nil {
		return err
	}
	if err := checkFile(file); err != nil {
		return err
	}
	algorithm, hash := getBestHash(file)
	if algorithm == "" {
		return errors.New("file for project " + mod.Name + " doesn't have a valid hash")
	}

	// Work on a copy, so a failure leaves the mod, which a screen may be showing, as it was
	updated := *mod
	updated.FileName = *file.Filename
	// Overwrite rather than keep the old value, so a version without a number doesn't leave a stale one behind
	updated.Version = versionNumberOf(version)
	updated.Download = core.ModDownload{
		URL:        *file.URL,
		HashFormat: algorithm,
		Hash:       hash,
	}
	updated.Update = make(map[string]map[string]interface{}, len(mod.Update))
	for source, data := range mod.Update {
		updated.Update[source] = maps.Clone(data)
	}
	if updated.Update["modrinth"] == nil {
		updated.Update["modrinth"] = make(map[string]interface{})
	}
	updated.Update["modrinth"]["version"] = *version.ID
	updated.Dependencies = buildDependencyList(version)
	if err := reparseUpdateData(&updated); err != nil {
		return err
	}
	*mod = updated
	return nil
}

// reparseUpdateData makes the update data that core parsed when the mod was read (which only core can set) agree with
// mod.Update, by writing the mod out and reading it back in memory.
func reparseUpdateData(mod *core.Mod) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(*mod); err != nil {
		return err
	}
	parsed, err := core.DecodeMod(buf.Bytes())
	if err != nil {
		return err
	}
	parsed.SetMetaPath(mod.GetFilePath())
	*mod = parsed
	return nil
}

func modrinthUpdateData(mod *core.Mod) (mrUpdateData, bool) {
	raw, ok := mod.GetParsedUpdateData("modrinth")
	if !ok {
		return mrUpdateData{}, false
	}
	data, ok := raw.(mrUpdateData)
	return data, ok
}

func (u mrUpdater) ResolveVersions(mods []*core.Mod) ([]string, error) {
	installed := make([]string, len(mods))
	var unique []string
	seen := make(map[string]bool)
	for i, mod := range mods {
		rawData, ok := mod.GetParsedUpdateData("modrinth")
		if !ok {
			continue
		}
		data, ok := rawData.(mrUpdateData)
		if !ok || data.InstalledVersion == "" {
			continue
		}
		installed[i] = data.InstalledVersion
		if !seen[data.InstalledVersion] {
			seen[data.InstalledVersion] = true
			unique = append(unique, data.InstalledVersion)
		}
	}

	numbers := make(map[string]string, len(unique))
	for batch := range slices.Chunk(unique, versionLookupBatchSize) {
		versions, err := mrDefaultClient.Versions.GetMultiple(batch)
		if err != nil {
			return nil, fmt.Errorf("failed to look up versions: %w", err)
		}
		for _, v := range versions {
			if v != nil && v.ID != nil {
				numbers[*v.ID] = versionNumberOf(v)
			}
		}
	}

	results := make([]string, len(mods))
	for i, id := range installed {
		results[i] = numbers[id]
	}
	return results, nil
}
