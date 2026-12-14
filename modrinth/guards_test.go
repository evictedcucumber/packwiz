package modrinth

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/cmdtest"
	"github.com/evictedcucumber/packwiz/internal/notice"
	modrinthApi "github.com/evictedcucumber/packwiz/modrinth/api"
	"github.com/jarcoal/httpmock"
)

func TestFindDependenciesReturnsALookupError(t *testing.T) {
	setupPackFixture(t)
	httpmock.Activate(t)
	httpmock.RegisterResponder("GET", `=~^https://api\.modrinth\.com/v2/projects`, httpmock.NewStringResponder(http.StatusInternalServerError, ""))

	pack, _ := setupPackFixture(t)
	if _, err := findDependencies(pack, []string{"lib1"}, nil, nil, false); err == nil {
		t.Error("findDependencies() hid a failed lookup")
	}
}

func TestNewFileMetaRefusesWhatTheAPILeftOut(t *testing.T) {
	pack, index := setupPackFixture(t)

	project, version, file := testProjectAndFile()
	version.Files = nil
	if _, err := newFileMeta(project, version, file, pack, &index, "", false); err == nil {
		t.Error("a version without files was accepted")
	}

	project, version, file = testProjectAndFile()
	file.URL = nil
	if _, err := newFileMeta(project, version, file, pack, &index, "", false); err == nil {
		t.Error("a file without a URL was accepted")
	}

	project, version, file = testProjectAndFile()
	project.ProjectType = nil
	if _, err := newFileMeta(project, version, file, pack, &index, "", false); err == nil {
		t.Error("a project without a type was accepted")
	}
}

func TestNewFileMetaRefusesUnsafeFileNames(t *testing.T) {
	pack, index := setupPackFixture(t)
	for _, name := range []string{"../evil.jar", "a/b.jar", `a\b.jar`, ".."} {
		project, version, file := testProjectAndFile()
		file.Filename = strPtr(name)
		if _, err := newFileMeta(project, version, file, pack, &index, "", false); err == nil {
			t.Errorf("file name %q was accepted", name)
		}
	}
}

func TestNewFileMetaRefusesADownloadThatIsNotHTTPS(t *testing.T) {
	pack, index := setupPackFixture(t)
	for _, u := range []string{"http://cdn.modrinth.com/a.jar", "ftp://cdn.modrinth.com/a.jar", "file:///etc/passwd", "//cdn.modrinth.com/a.jar", "a.jar", "https://cdn.modrinth.com/a b%.jar"} {
		project, version, file := testProjectAndFile()
		file.URL = strPtr(u)
		if _, err := newFileMeta(project, version, file, pack, &index, "", false); err == nil {
			t.Errorf("download URL %q was accepted", u)
		}
	}
}

func TestNewFileMetaDoesNotTrustTheSlugAsAPath(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	project.Slug = strPtr("../../escape")
	mod, err := newFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(mod.GetFilePath()); got != "test-project"+core.MetaExtension {
		t.Errorf("metadata file = %q, want one made from the title", got)
	}
}

func TestCreateFileMetaWontReplaceAnotherProjectsFile(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path := filepath.Join("mods", "test-project"+core.MetaExtension)
	if err := os.MkdirAll("mods", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("name = \"mine\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := createFileMeta(project, version, file, pack, &index, "", false); err == nil {
		t.Fatal("an unrelated file was overwritten")
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "mine") {
		t.Errorf("the file was changed: %s", data)
	}
}

func TestPlanAppliedAfterTheDependencyWasAddedSkipsIt(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	lib, libVersion, libFile := testProjectAndFile()
	lib.ID, lib.Title, lib.Slug = strPtr("lib1"), strPtr("Lib"), strPtr("lib")
	libVersion.ID = strPtr("lv1")
	plan := &installPlan{pack: pack, project: project, version: version, file: file,
		deps: []depMetadataStore{{projectInfo: lib, versionInfo: libVersion, fileInfo: libFile}}}

	// The dependency arrives by another route after the plan was made
	if _, err := createFileMeta(lib, libVersion, libFile, pack, &index, "", true); err != nil {
		t.Fatal(err)
	}
	var added []string
	if err := plan.apply(&index, true, func(d depMetadataStore) { added = append(added, *d.projectInfo.Title) }); err != nil {
		t.Fatal(err)
	}
	if len(added) != 0 {
		t.Errorf("dependency added again: %v", added)
	}
}

func TestFixDoesNotOverwriteASideChangedSincePlanned(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path, err := createFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	plan := &fixPlan{changes: []*fileChange{{path: path, name: "Test Project", side: &sideChange{from: core.ClientSide, to: core.UniversalSide}}}}
	changed, err := plan.apply(&pack, &index)
	if err == nil || changed != 0 {
		t.Errorf("apply() = %d, %v; want a refusal as the side is not what was planned from", changed, err)
	}
	mod, _ := core.LoadMod(path)
	if mod.Side != core.UniversalSide {
		t.Errorf("side = %q, want it left as it was", mod.Side)
	}
}

func TestAddPlanApplyOfAnEmptyPlanIsAnError(t *testing.T) {
	for _, plan := range []*AddPlan{nil, {}} {
		if _, err := plan.Apply(false); err == nil {
			t.Errorf("Apply() of %+v returned no error", plan)
		}
	}
}

func TestAddPlanApplyRefusesAProjectRemovedSinceItWasPlanned(t *testing.T) {
	addedOlder(t, false)
	plan := planAgain(t)

	index, err := mustPack(t).LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	if err := index.RemoveFile("mods/main-slug.pw.toml"); err != nil {
		t.Fatal(err)
	}
	if err := index.Write(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("mods/main-slug.pw.toml"); err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Apply(false); err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Errorf("Apply() returned %v, want an error that says the pack has changed", err)
	}
	if _, err := os.Stat("mods/main-slug.pw.toml"); err == nil {
		t.Error("the removed project was added again")
	}
}

func TestFixesApplyDoesNotOverwriteASideChangedSincePlanned(t *testing.T) {
	pack, index, libPath, _ := fixPackWithAServerModAModNeeds(t)
	saveFixture(t, pack, index)
	fixes := CheckPack(pack, index).PlanFixes()

	mod := loadModAt(t, libPath)
	mod.Side = core.ClientSide
	if _, _, err := mod.Write(); err != nil {
		t.Fatal(err)
	}
	if changed, err := fixes.Apply(); err == nil || changed != 0 {
		t.Errorf("Apply() = %d, %v; want a refusal as the side is not what was planned from", changed, err)
	}
	if got := loadModAt(t, libPath).Side; got != core.ClientSide {
		t.Errorf("side = %q, want the change made since kept", got)
	}
}

func TestDoUpdateRefusesWhatCannotBeUpdatedTo(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path, err := createFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := core.LoadMod(path)
	if err != nil {
		t.Fatal(err)
	}

	noFiles := &modrinthApi.Version{ID: strPtr("v2")}
	noName := &modrinthApi.Version{ID: strPtr("v2"), Files: []*modrinthApi.File{{URL: strPtr("https://x/y.jar")}}}
	for name, state := range map[string]interface{}{
		"no state":    nil,
		"no version":  cachedStateStore{},
		"no files":    cachedStateStore{Version: noFiles},
		"a nameless":  cachedStateStore{Version: noName},
		"a nil entry": cachedStateStore{Version: &modrinthApi.Version{ID: strPtr("v2"), Files: []*modrinthApi.File{nil}}},
	} {
		if err := (mrUpdater{}).DoUpdate([]*core.Mod{&mod}, []interface{}{state}); err == nil {
			t.Errorf("DoUpdate() with %s returned no error", name)
		}
	}
	if mod.FileName != "test.jar" {
		t.Errorf("the mod was changed to %q by a refused update", mod.FileName)
	}
}

func TestApplyVersionKeepsTheParsedUpdateDataInStep(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path, err := createFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := core.LoadMod(path)
	if err != nil {
		t.Fatal(err)
	}

	_, newVersion, newFile := testProjectAndFile()
	newVersion.ID = strPtr("v2")
	if err := applyVersion(&mod, newVersion, newFile); err != nil {
		t.Fatal(err)
	}
	if got, ok := mod.Update["modrinth"]["version"].(string); !ok || got != "v2" {
		t.Errorf("update version = %#v, want the string v2", mod.Update["modrinth"]["version"])
	}
	if data, _ := modrinthUpdateData(&mod); data.InstalledVersion != "v2" {
		t.Errorf("parsed update data is at %q, want v2", data.InstalledVersion)
	}
	if mod.GetFilePath() != path {
		t.Errorf("the mod's path is %q, want %q", mod.GetFilePath(), path)
	}
}

func TestApplyVersionKeepsTheRestOfTheMod(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path, err := createFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := core.LoadMod(path)
	if err != nil {
		t.Fatal(err)
	}
	mod.Pin = true
	mod.AddedAsDependency = true
	mod.Option = &core.ModOption{Optional: true, Description: "extra", Default: true}
	mod.ConfigFiles = &[]string{"config/test.toml"}

	_, newVersion, newFile := testProjectAndFile()
	newVersion.ID = strPtr("v2")
	newVersion.Dependencies = []*modrinthApi.Dependency{{ProjectID: strPtr("lib1"), DependencyType: strPtr("required")}}
	if err := applyVersion(&mod, newVersion, newFile); err != nil {
		t.Fatal(err)
	}

	if want := (core.ModDependency{ID: "lib1", Type: "required"}); len(mod.Dependencies) != 1 || mod.Dependencies[0] != want {
		t.Errorf("Dependencies = %v, want [%v]", mod.Dependencies, want)
	}
	if mod.Option == nil || *mod.Option != (core.ModOption{Optional: true, Description: "extra", Default: true}) {
		t.Errorf("Option = %+v, want it kept", mod.Option)
	}
	if got := mod.ConfigEntries(); len(got) != 1 || got[0] != "config/test.toml" {
		t.Errorf("ConfigFiles = %v, want it kept", got)
	}
	if !mod.Pin || !mod.AddedAsDependency || mod.Name != "Test Project" {
		t.Errorf("mod = %+v, want its pin, dependency mark and name kept", mod)
	}
	if mod.GetFilePath() != path {
		t.Errorf("the mod's path is %q, want %q", mod.GetFilePath(), path)
	}
}

func TestApplyVersionThatFailsLeavesTheModAsItWas(t *testing.T) {
	pack, index := setupPackFixture(t)
	project, version, file := testProjectAndFile()
	path, err := createFileMeta(project, version, file, pack, &index, "", false)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := core.LoadMod(path)
	if err != nil {
		t.Fatal(err)
	}
	// Update data that can't be parsed again, so the failure comes after the fields are set
	mod.Update["modrinth"]["mod-id"] = []string{"not", "a", "string"}
	download, installed := mod.Download, mod.Update["modrinth"]["version"]

	_, newVersion, newFile := testProjectAndFile()
	newVersion.ID = strPtr("v2")
	newFile.Filename = strPtr("new.jar")
	if err := applyVersion(&mod, newVersion, newFile); err == nil {
		t.Fatal("applyVersion() accepted update data it can't read back")
	}

	if mod.FileName != "test.jar" || mod.Download != download || mod.Version != "1.2.3" {
		t.Errorf("mod = %+v, want its file, download and version as they were", mod)
	}
	if got := mod.Update["modrinth"]["version"]; got != installed {
		t.Errorf("update version = %v, want it unchanged", got)
	}
}

func TestANullDependencyTypeIsNotRequiredWhereverItIsRead(t *testing.T) {
	_, version, _ := testProjectAndFile()
	version.Dependencies = []*modrinthApi.Dependency{nil, {ProjectID: strPtr("lib1")}}

	if deps := buildDependencyList(version); len(deps) != 1 || deps[0].Type == "required" {
		t.Errorf("the recorded dependencies are %+v, want one that isn't required", deps)
	}
	pack, index := setupPackFixture(t)
	project, _, file := testProjectAndFile()
	plan := &installPlan{pack: pack, project: project, version: version, file: file}
	if err := plan.lookUpDependencies(&index); err != nil || plan.requiresDependencies {
		t.Errorf("lookUpDependencies() = %v with requiresDependencies %v, want nothing required", err, plan.requiresDependencies)
	}
}

func TestConfirmUpdateSurvivesAFileWithoutAName(t *testing.T) {
	cmdtest.SetStdin(t, "n\n")
	project, version, file := testProjectAndFile()
	version.VersionNumber = nil
	file.Filename = nil
	plan := &installPlan{project: project, version: version, file: file, existing: &core.Mod{Name: "Test Project", FileName: "old.jar"}}
	if update, err := confirmUpdate(plan); err != nil || update {
		t.Errorf("confirmUpdate() = %v, %v; want it declined", update, err)
	}
}

func TestFindDependenciesSkipsADependencyWhoseFileHasNoURL(t *testing.T) {
	pack, _ := setupPackFixture(t)
	httpmock.Activate(t)
	httpmock.RegisterResponder("GET", `=~^https://api\.modrinth\.com/v2/projects`, httpmock.NewJsonResponderOrPanic(200, []map[string]any{
		{"id": "lib1", "slug": "lib", "title": "Lib", "project_type": "mod"},
	}))
	httpmock.RegisterResponder("GET", `=~^https://api\.modrinth\.com/v2/project/lib1/version`, httpmock.NewJsonResponderOrPanic(200, []map[string]any{
		{"id": "lv1", "project_id": "lib1", "version_number": "1", "version_type": "release", "date_published": "2024-01-01T00:00:00Z",
			"files": []map[string]any{{"filename": "lib.jar", "primary": true, "hashes": map[string]string{"sha512": "ab"}}}},
	}))
	var found []depMetadataStore
	var err error
	notices := notice.Collect(func() { found, err = findDependencies(pack, []string{"lib1"}, nil, nil, false) })
	if err != nil || len(found) != 0 || len(notices) == 0 {
		t.Errorf("findDependencies() = %v, %v with notices %v; want the dependency skipped, with a notice", found, err, notices)
	}
}
