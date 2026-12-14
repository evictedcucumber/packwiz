package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/cmdtest"
)

func sha256Of(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("ReadFile(%s) returned error: %v", file, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// What a change to a mod writes is in step: the index has the mod's file hash and the pack has the index's.
func assertIndexFollowsTheMod(t *testing.T, modFile string) {
	t.Helper()
	index, err := os.ReadFile("index.toml")
	if err != nil {
		t.Fatalf("ReadFile() returned error: %v", err)
	}
	if want := sha256Of(t, modFile); !bytes.Contains(index, []byte(want)) {
		t.Errorf("index.toml doesn't have the hash of %s (%s):\n%s", modFile, want, index)
	}
	pack, err := core.LoadPack()
	if err != nil {
		t.Fatalf("LoadPack() returned error: %v", err)
	}
	if want := sha256Of(t, "index.toml"); pack.Index.Hash != want {
		t.Errorf("pack.toml has index hash %q, want %q", pack.Index.Hash, want)
	}
}

func TestPinAndMarkDependencyKeepTheIndexAndItsHashInStep(t *testing.T) {
	setUpListFixture(t)
	cmdtest.CaptureStdout(t, func() { PinCmd.Run(PinCmd, []string{"alpha"}) })
	assertIndexFollowsTheMod(t, "mods/alpha.pw.toml")
	cmdtest.CaptureStdout(t, func() { UnpinCmd.Run(UnpinCmd, []string{"alpha"}) })
	assertIndexFollowsTheMod(t, "mods/alpha.pw.toml")
	cmdtest.CaptureStdout(t, func() { MarkDependencyCmd.Run(MarkDependencyCmd, []string{"gamma"}) })
	assertIndexFollowsTheMod(t, "mods/gamma.pw.toml")
	assertIndexFollowsTheMod(t, "mods/alpha.pw.toml")
}

func TestUpdateAllWithAFailingUpdateAppliesTheRestAndExitsWithOne(t *testing.T) {
	if os.Getenv("PACKWIZ_TEST_UPDATE_ALL_FAILS") == "1" {
		setUpUpdateFixture(t, fakeUpdater{checks: map[string]core.UpdateCheck{
			"Alpha": {UpdateAvailable: true, UpdateString: "a", CachedState: "alpha-2.jar"},
			"Beta":  {UpdateAvailable: true, UpdateString: "b", CachedState: "beta-2.jar"},
		}}, "Alpha", "Beta")
		core.Updaters["fake"] = pickyUpdater{fakeUpdater: core.Updaters["fake"].(fakeUpdater)}
		setUpdateAll(t)
		cmdtest.SetStdin(t, "y\n")
		UpdateCmd.Run(UpdateCmd, nil)
		return // not reached when the command exits as it should
	}

	process := exec.Command(os.Args[0], "-test.run=^TestUpdateAllWithAFailingUpdateAppliesTheRestAndExitsWithOne$")
	process.Env = append(os.Environ(), "PACKWIZ_TEST_UPDATE_ALL_FAILS=1")
	out, err := process.CombinedOutput()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("the command ended with %v, want exit status 1\noutput: %s", err, out)
	}
	if strings.Contains(string(out), "Files updated!") {
		t.Errorf("output says the files were updated although one failed:\n%s", out)
	}
	for _, want := range []string{"failed to update Beta", "1 of 2 updates failed."} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

// pickyUpdater fails to update Beta and updates the rest, and writes what it did to the mod it was given.
type pickyUpdater struct{ fakeUpdater }

func (pickyUpdater) DoUpdate(mods []*core.Mod, state []interface{}) error {
	if mods[0].Name == "Beta" {
		return errors.New("disk full")
	}
	mods[0].FileName = state[0].(string)
	return nil
}

func TestApplyUpdatesUpdatesWhatItCanWhenOneFails(t *testing.T) {
	setUpUpdateFixture(t, fakeUpdater{checks: map[string]core.UpdateCheck{
		"Alpha": {UpdateAvailable: true, UpdateString: "a", CachedState: "alpha-2.jar"},
		"Beta":  {UpdateAvailable: true, UpdateString: "b", CachedState: "beta-2.jar"},
	}}, "Alpha", "Beta")
	core.Updaters["fake"] = pickyUpdater{fakeUpdater: core.Updaters["fake"].(fakeUpdater)}
	pack, _ := core.LoadPack()
	mods, index := loadFixtureMods(t, pack)
	search := FindUpdates(pack, []*core.Mod{mods["Alpha"], mods["Beta"]}, nil)

	updated, errs := ApplyUpdates(&index, search.Offers)
	if len(updated) != 1 || updated[0].Name != "Alpha" || len(errs) != 1 || !strings.Contains(errs[0].Error(), "Beta") {
		t.Errorf("ApplyUpdates() = %v, %v, want Alpha updated and one error about Beta", updated, errs)
	}
}

// shortUpdater answers fewer checks than it was asked
type shortUpdater struct{ fakeUpdater }

func (shortUpdater) CheckUpdate([]*core.Mod, core.Pack) ([]core.UpdateCheck, error) {
	return nil, nil
}

func TestFindUpdatesFailsASourceThatAnswersTheWrongNumberOfChecks(t *testing.T) {
	setUpUpdateFixture(t, fakeUpdater{}, "Alpha", "Beta")
	core.Updaters["fake"] = shortUpdater{}
	pack, _ := core.LoadPack()
	mods, _ := loadFixtureMods(t, pack)

	search := FindUpdates(pack, []*core.Mod{mods["Alpha"], mods["Beta"]}, nil)
	if search.FailedChecks() != 2 || len(search.Offers) != 0 {
		t.Errorf("the search is %+v, want both mods failed", search)
	}
}

func TestUpdateAllWithAModIsAnError(t *testing.T) {
	setUpdateAll(t)
	if err := UpdateCmd.Args(UpdateCmd, []string{"alpha"}); err == nil {
		t.Error("--all with a mod was accepted")
	}
}

func TestRelateConfigPathRefusesWhatIsOutsideThePack(t *testing.T) {
	setUpConfigFixture(t)
	pack, _ := core.LoadPack()
	index, _ := pack.LoadIndex()
	for _, path := range []string{"../x.json", "..", ".", "../config/alpha.json"} {
		if got, err := relateConfigPath(index, nil, path, false); err == nil {
			t.Errorf("relateConfigPath(%q) = %q, want an error", path, got)
		}
	}
	if got, err := relateConfigPath(index, nil, "config/alpha.json", false); err != nil || got != "config/alpha.json" {
		t.Errorf("relateConfigPath() = %q, %v, want the path", got, err)
	}
}

func TestReinitKeepsWhatInitDoesNotAsk(t *testing.T) {
	cmdtest.Chdir(t)
	previous := core.Pack{
		Description: "kept",
		Options:     map[string]interface{}{"acceptable-game-versions": []interface{}{"1.20"}},
		ConfigFiles: map[string][]string{core.ConfigOwnerPack: {"options.txt"}, "fabric": {"a.json"}},
	}
	previous.Versions = map[string]string{"minecraft": "1.21.1", "fabric": "1"}
	out := cmdtest.CaptureStdout(t, func() {
		if _, err := createPackKeeping(NewPack{Name: "P", Version: "1", MCVersion: "1.21.1", Loader: "neoforge", LoaderVersion: "21"}, &previous, false, nil); err != nil {
			t.Fatalf("createPackKeeping() returned error: %v", err)
		}
	})
	pack, err := core.LoadPack()
	if err != nil {
		t.Fatalf("LoadPack() returned error: %v", err)
	}
	if pack.Description != "kept" || pack.Options["acceptable-game-versions"] == nil {
		t.Errorf("the pack is %+v, want its description and options kept", pack)
	}
	if got := pack.ConfigFiles[core.ConfigOwnerPack]; len(got) != 1 || got[0] != "options.txt" {
		t.Errorf("config files of the pack are %v, want options.txt", got)
	}
	if _, ok := pack.ConfigFiles["fabric"]; ok || !strings.Contains(out, "fabric") {
		t.Errorf("fabric's config files are %v and output %q, want them dropped and said", pack.ConfigFiles, out)
	}
}

func TestInitReadValueTakesALastLineWithoutANewline(t *testing.T) {
	cmdtest.SetStdin(t, "answer")
	var got string
	cmdtest.CaptureStdout(t, func() { got = initReadValue("q: ", "def") })
	if got != "answer" {
		t.Errorf("initReadValue() = %q, want answer", got)
	}
}

func TestManPagesAreDatedInUTCFromSourceDateEpoch(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "86400")
	dir := t.TempDir()
	if err := writeManPages(rootCmd, dir); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dir + "/packwiz.1")
	if want := time.Unix(86400, 0).UTC().Format("Jan 2006"); !strings.Contains(string(data), want) {
		t.Errorf("the page isn't dated %q:\n%.300s", want, data)
	}
}

func TestEscapeInlineEscapesAutolinks(t *testing.T) {
	for text, want := range map[string]string{
		"https://x.org": `https\://x.org`,
		"www.x.org":     `www\.x.org`,
		"a@b.org":       `a\@b.org`,
	} {
		if got := escapeInline(text); got != want {
			t.Errorf("escapeInline(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSortModsKeepsEqualNamesInFileOrder(t *testing.T) {
	a, b := &core.Mod{Name: "Same"}, &core.Mod{Name: "same"}
	mods := []*core.Mod{b, a}
	SortMods(mods)
	if mods[0] != a {
		t.Errorf("SortMods() put %q first, want the same order whatever it was given in", mods[0].Name)
	}
}
