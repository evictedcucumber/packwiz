package modrinth

import (
	"encoding/json"
	"testing"

	"github.com/evictedcucumber/packwiz/core"
)

func TestPackFileSizeSurvivesOver4GiB(t *testing.T) {
	// FileSize must not truncate sizes of 4GiB or more.
	const overFourGiB uint64 = 5_000_000_000 // > math.MaxUint32 (4294967295)

	pf := PackFile{Path: "mods/big.jar", FileSize: overFourGiB}
	data, err := json.Marshal(pf)
	if err != nil {
		t.Fatalf("json.Marshal() returned error: %v", err)
	}

	var decoded PackFile
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() returned error: %v", err)
	}
	if decoded.FileSize != overFourGiB {
		t.Errorf("FileSize round-trip = %d, want %d", decoded.FileSize, overFourGiB)
	}
}

func TestCanBeIncludedDirectlyURLModeNoRestrict(t *testing.T) {
	mod := &core.Mod{Download: core.ModDownload{Mode: core.ModeURL, URL: "https://example.com/foo.jar"}}
	if !canBeIncludedDirectly(mod, false) {
		t.Error("expected true when restrictDomains is false")
	}
}

func TestCanBeIncludedDirectlyEmptyModeNoRestrict(t *testing.T) {
	mod := &core.Mod{Download: core.ModDownload{Mode: "", URL: "https://example.com/foo.jar"}}
	if !canBeIncludedDirectly(mod, false) {
		t.Error("expected true when restrictDomains is false and mode is empty")
	}
}

func TestCanBeIncludedDirectlyNonURLMode(t *testing.T) {
	mod := &core.Mod{Download: core.ModDownload{Mode: "metadata:curseforge", URL: "https://cdn.modrinth.com/foo.jar"}}
	if canBeIncludedDirectly(mod, false) {
		t.Error("expected false for a non-URL download mode, regardless of restrictDomains")
	}
	if canBeIncludedDirectly(mod, true) {
		t.Error("expected false for a non-URL download mode, regardless of restrictDomains")
	}
}

func TestCanBeIncludedDirectlyWhitelistedHosts(t *testing.T) {
	whitelisted := []string{
		"https://cdn.modrinth.com/data/foo/versions/bar/baz.jar",
		"https://github.com/foo/bar/releases/download/v1/baz.jar",
		"https://raw.githubusercontent.com/foo/bar/main/baz.jar",
		"https://gitlab.com/foo/bar/-/raw/main/baz.jar",
	}
	for _, u := range whitelisted {
		mod := &core.Mod{Download: core.ModDownload{Mode: core.ModeURL, URL: u}}
		if !canBeIncludedDirectly(mod, true) {
			t.Errorf("expected true for whitelisted host URL %q with restrictDomains=true", u)
		}
	}
}

func TestCanBeIncludedDirectlyNonWhitelistedHostRestricted(t *testing.T) {
	mod := &core.Mod{Download: core.ModDownload{Mode: core.ModeURL, URL: "https://example.com/foo.jar"}}
	if canBeIncludedDirectly(mod, true) {
		t.Error("expected false for a non-whitelisted host with restrictDomains=true")
	}
}

func TestCanBeIncludedDirectlyEmptyModeRestrictedWhitelisted(t *testing.T) {
	mod := &core.Mod{Download: core.ModDownload{Mode: "", URL: "https://github.com/foo/bar"}}
	if !canBeIncludedDirectly(mod, true) {
		t.Error("expected true for empty mode with a whitelisted host and restrictDomains=true")
	}
}

func TestCanBeIncludedDirectlyOnlyForHTTPSOnAWhitelistedHostWithItsOwnPort(t *testing.T) {
	for u, want := range map[string]bool{
		"https://cdn.modrinth.com/a.jar":          true,
		"https://CDN.Modrinth.com/a.jar":          true,
		"http://cdn.modrinth.com/a.jar":           false,
		"https://cdn.modrinth.com:8443/a.jar":     false,
		"https://cdn.modrinth.com.evil.com/a.jar": false,
		"https://evil.com/cdn.modrinth.com/a.jar": false,
		"https://cdn.modrinth.com@evil.com/a.jar": false,
		"ftp://cdn.modrinth.com/a.jar":            false,
		"not a url":                               false,
	} {
		mod := &core.Mod{Download: core.ModDownload{Mode: core.ModeURL, URL: u}}
		if got := canBeIncludedDirectly(mod, true); got != want {
			t.Errorf("canBeIncludedDirectly(%q, true) = %v, want %v", u, got, want)
		}
	}
}
