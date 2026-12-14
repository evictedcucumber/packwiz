package cmdshared

import (
	"encoding/json"
	"github.com/evictedcucumber/packwiz/core"
	"io"
	"sort"
	"time"
)

type McVersionManifest struct {
	Latest struct {
		Release  string `json:"release"`
		Snapshot string `json:"snapshot"`
	} `json:"latest"`
	Versions []struct {
		ID          string    `json:"id"`
		ReleaseTime time.Time `json:"releaseTime"`
	} `json:"versions"`
}

func (m McVersionManifest) IsValid(version string) bool {
	for _, v := range m.Versions {
		if v.ID == version {
			return true
		}
	}
	return false
}

func GetValidMCVersions() (McVersionManifest, error) {
	res, err := core.GetOKWithUA("https://launchermeta.mojang.com/mc/game/version_manifest.json", "application/json")
	if err != nil {
		return McVersionManifest{}, err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, core.MaxMetadataSize))
	out := McVersionManifest{}
	err = dec.Decode(&out)
	if err != nil {
		return McVersionManifest{}, err
	}
	sort.Slice(out.Versions, func(i, j int) bool {
		return out.Versions[i].ReleaseTime.After(out.Versions[j].ReleaseTime)
	})
	return out, nil
}
