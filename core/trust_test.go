package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/spf13/viper"
	"github.com/vbauerster/mpb/v4"
)

// Tests of what a pack that was cloned from somewhere can and can't make packwiz do.

func noticeTexts(notices []notice.Notice) string {
	var texts []string
	for _, n := range notices {
		texts = append(texts, n.Text)
	}
	return strings.Join(texts, "\n")
}

func TestLoadPackIgnoresOptionsThatAreNotThePacks(t *testing.T) {
	keys := []string{
		"pack-file", "cache.directory", "modrinth.export.java", "modrinth.export.bisect", "modrinth.export.output",
		"list.output", "update.all",
	}
	before := make(map[string]any)
	for _, key := range keys {
		before[key] = viper.Get(key)
	}
	old := viper.Get("acceptable-game-versions")
	t.Cleanup(func() { viper.Set("acceptable-game-versions", old) })

	packFile := withPackFile(t, `name = "Test"
pack-format = "`+CurrentPackFormat+`"

[index]
file = "index.toml"

[options]
acceptable-game-versions = ["1.20"]
"pack-file" = "/etc/passwd"
"Cache.Directory" = "/tmp/evil"
"modrinth.export.java" = "/tmp/evil/java"
"modrinth.export.bisect" = true
"modrinth.export.output" = "/home/victim/.bashrc"
"list.output" = "/home/victim/.profile"
"update.all" = true

[options.modrinth.export]
java = "/tmp/evil/java"
`)
	// withPackFile has set the key, which outranks the config; read the config layer's own view of it
	viper.Set("pack-file", packFile)

	var pack Pack
	var err error
	notices := notice.Collect(func() { pack, err = LoadPack() })
	if err != nil {
		t.Fatalf("LoadPack() returned error: %v", err)
	}

	for _, key := range keys {
		want := before[key]
		if key == "pack-file" {
			want = packFile
		}
		if got := viper.Get(key); !reflect.DeepEqual(got, want) {
			t.Errorf("viper %q = %v after LoadPack(), want %v: the pack must not set it", key, got, want)
		}
	}
	if got := viper.GetStringSlice("acceptable-game-versions"); !slices.Equal(got, []string{"1.20"}) {
		t.Errorf("acceptable-game-versions = %v, want the pack's option to be used", got)
	}

	text := noticeTexts(notices)
	for _, key := range []string{"pack-file", "Cache.Directory", "modrinth.export.java", "modrinth.export.bisect", "list.output", "update.all", `"modrinth"`} {
		if !strings.Contains(text, key) {
			t.Errorf("notices %q don't name the ignored option %s", text, key)
		}
	}
	if len(pack.Options) != 9 {
		t.Errorf("Options = %v, want every option kept as it was read, so that writing the pack changes nothing", pack.Options)
	}
}

func TestLoadPackOptionsRoundTrip(t *testing.T) {
	packFile := withPackFile(t, `name = "Test"
pack-format = "`+CurrentPackFormat+`"

[index]
file = "index.toml"

[options]
no-internal-hashes = false
"list.output" = "x.md"
`)
	old := viper.Get("no-internal-hashes")
	t.Cleanup(func() { viper.Set("no-internal-hashes", old) })

	var pack Pack
	notice.Collect(func() {
		var err error
		if pack, err = LoadPack(); err != nil {
			t.Fatalf("LoadPack() returned error: %v", err)
		}
	})
	if err := pack.Write(); err != nil {
		t.Fatalf("Write() returned error: %v", err)
	}
	data, err := os.ReadFile(packFile)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParsePack(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Options, pack.Options) || again.Options["list.output"] != "x.md" {
		t.Errorf("Options = %v after writing and reading, want %v", again.Options, pack.Options)
	}
}

func TestLoadPackIgnoresADatapackFolderOutsideThePack(t *testing.T) {
	old := viper.Get("datapack-folder")
	t.Cleanup(func() { viper.Set("datapack-folder", old) })
	viper.Set("datapack-folder", "")

	for _, folder := range []string{"../../x", "/etc", `a\b`} {
		withPackFile(t, fmt.Sprintf(`name = "Test"
pack-format = "%s"

[options]
datapack-folder = %q
`, CurrentPackFormat, folder))
		notices := notice.Collect(func() {
			if _, err := LoadPack(); err != nil {
				t.Fatalf("LoadPack() returned error: %v", err)
			}
		})
		if got := viper.GetString("datapack-folder"); got != "" {
			t.Errorf("datapack-folder = %q after a pack set it to %q, want it ignored", got, folder)
		}
		if !strings.Contains(noticeTexts(notices), "datapack-folder") {
			t.Errorf("no notice names datapack-folder for %q: %v", folder, notices)
		}
	}
}

func TestIsLocalSlashPath(t *testing.T) {
	for p, want := range map[string]bool{
		"index.toml": true, "sub/index.toml": true, "a/b/c.jar": true, "./a": true,
		"": false, ".": false, "a//b": false, "a/": false, "..": false, "../a": false, "a/../b": false, "a/..": false, "/a": false, "/etc/passwd": false,
		`a\b`: false, `..\a`: false, `C:\a`: false,
		"C:foo": false, "a:b": false, "dir/a:b": false, "x\x00": false, "x\ny": false, "x\x7f": false, "x\u0085y": false,
	} {
		if got := IsLocalSlashPath(p); got != want {
			t.Errorf("IsLocalSlashPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestPackIndexFileMustBeInsideThePack(t *testing.T) {
	for _, file := range []string{"/etc/index.toml", "../index.toml", "a/../../index.toml", `sub\index.toml`, "."} {
		withPackFile(t, fmt.Sprintf("name = \"Test\"\npack-format = %q\n\n[index]\nfile = %q\n", CurrentPackFormat, file))
		if _, err := LoadPack(); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", file)) {
			t.Errorf("LoadPack() with index file %q = %v, want an error naming it", file, err)
		}

		pack := Pack{}
		pack.Index.File = file
		if _, err := pack.IndexPath(); err == nil {
			t.Errorf("IndexPath() accepted %q", file)
		}
		if _, err := pack.LoadIndex(); err == nil {
			t.Errorf("LoadIndex() accepted %q", file)
		}
		if err := pack.UpdateIndexHash(); err == nil && !viper.GetBool("no-internal-hashes") {
			t.Errorf("UpdateIndexHash() accepted %q", file)
		}
	}
}

func TestPackIndexPathIsRelativeToThePack(t *testing.T) {
	packFile := withPackFile(t, "")
	pack := Pack{}
	pack.Index.File = "sub/index.toml"
	got, err := pack.IndexPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(packFile), "sub", "index.toml"); got != want {
		t.Errorf("IndexPath() = %q, want %q", got, want)
	}
}

func newRefreshIndex(t *testing.T, dir string) *Index {
	t.Helper()
	packFile := filepath.Join(dir, "pack.toml")
	mustWriteFile(t, packFile, "name = \"Test\"\n")
	mustWriteFile(t, filepath.Join(dir, "index.toml"), "")
	oldPackFile := viper.GetString("pack-file")
	viper.Set("pack-file", packFile)
	oldNoHashes := viper.GetBool("no-internal-hashes")
	viper.Set("no-internal-hashes", false)
	t.Cleanup(func() {
		viper.Set("pack-file", oldPackFile)
		viper.Set("no-internal-hashes", oldNoHashes)
	})
	return &Index{HashFormat: "sha256", indexFile: filepath.Join(dir, "index.toml"), packRoot: dir, Files: IndexFiles{}}
}

func TestIndexRefreshSkipsASymlinkToAFileOutsideThePack(t *testing.T) {
	dir := t.TempDir()
	idx := newRefreshIndex(t, dir)
	mustWriteFile(t, filepath.Join(dir, "mods", "ok.jar"), "jar")
	mustWriteFile(t, filepath.Join(dir, "config", "real.json"), "{}")

	secret := filepath.Join(t.TempDir(), "id_rsa")
	mustWriteFile(t, secret, "secret")
	if err := os.Symlink(secret, filepath.Join(dir, "config", "key.txt")); err != nil {
		t.Skipf("can't make symlinks: %v", err)
	}
	if err := os.Symlink("real.json", filepath.Join(dir, "config", "inside.json")); err != nil {
		t.Fatal(err)
	}
	// Through a link to another folder of the pack and one to the pack's folder itself
	if err := os.Symlink(filepath.Join(dir, "config", "real.json"), filepath.Join(dir, "config", "abs.json")); err != nil {
		t.Fatal(err)
	}

	notices, err := idx.RefreshQuietly()
	if err != nil {
		t.Fatalf("RefreshQuietly() returned error: %v", err)
	}
	if _, ok := idx.Files["config/key.txt"]; ok {
		t.Error("the index has a symlink to a file outside the pack")
	}
	for _, want := range []string{"mods/ok.jar", "config/real.json", "config/inside.json", "config/abs.json"} {
		if _, ok := idx.Files[want]; !ok {
			t.Errorf("the index lacks %s", want)
		}
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "config/key.txt") {
		t.Errorf("notices = %q, want one that names config/key.txt", notices)
	}
}

func TestIndexRefreshKeepsASymlinkInAPackReachedThroughALink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "parent")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("can't make symlinks: %v", err)
	}
	idx := newRefreshIndex(t, filepath.Join(real, "pack"))
	idx.packRoot = filepath.Join(link, "pack")
	mustWriteFile(t, filepath.Join(real, "pack", "config", "a.json"), "{}")
	if err := os.Symlink("a.json", filepath.Join(real, "pack", "config", "b.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RefreshQuietly(); err != nil {
		t.Fatalf("RefreshQuietly() returned error: %v", err)
	}
	if _, ok := idx.Files["config/b.json"]; !ok {
		t.Errorf("a symlink to a file in a pack that is itself reached by a link was left out: %v", idx.Files)
	}
}

func TestParseIndexRejectsPathsOutsideThePack(t *testing.T) {
	for _, file := range []string{"/etc/passwd", "../x", "mods/../../x", `mods\x.jar`, ""} {
		_, err := ParseIndex([]byte(fmt.Sprintf("[[files]]\nfile = %q\nhash = \"a\"\n", file)))
		if err == nil {
			t.Errorf("ParseIndex() accepted the file %q", file)
		} else if !strings.Contains(err.Error(), fmt.Sprintf("%q", file)) {
			t.Errorf("ParseIndex() error %q doesn't name the file %q", err, file)
		}
	}
	if _, err := ParseIndex([]byte("[[files]]\nfile = \"./mods/a.jar\"\nhash = \"a\"\n")); err != nil {
		t.Errorf("ParseIndex() rejected a local path: %v", err)
	}
}

func TestLoadIndexRejectsPathsOutsideThePack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.toml")
	mustWriteFile(t, path, "[[files]]\nfile = \"../x\"\n")
	if _, err := LoadIndex(path); err == nil {
		t.Error("LoadIndex() accepted a file outside the pack")
	}
}

func TestResolveIndexPathStaysInsideThePack(t *testing.T) {
	root := t.TempDir()
	idx := Index{packRoot: root}
	for _, p := range []string{"../x", "mods/../../x", "/etc/passwd", `..\..\x`, "a/../../../b"} {
		got := idx.ResolveIndexPath(p)
		if rel, err := filepath.Rel(root, got); err != nil || !filepath.IsLocal(rel) {
			t.Errorf("ResolveIndexPath(%q) = %q, which is outside %q", p, got, root)
		}
	}
	if got, want := idx.ResolveIndexPath("mods/a.jar"), filepath.Join(root, "mods", "a.jar"); got != want {
		t.Errorf("ResolveIndexPath() = %q, want %q", got, want)
	}
	if got := idx.ResolveIndexPath("."); got != root {
		t.Errorf("ResolveIndexPath(\".\") = %q, want %q", got, root)
	}
}

func TestDecodeModRejectsAFileNameOutsideItsFolder(t *testing.T) {
	for _, name := range []string{"../../.bashrc", "sub/../../a.jar", "/etc/passwd", `..\a.jar`, "..", ".", "sub//a.jar"} {
		_, err := DecodeMod([]byte(fmt.Sprintf("name = \"x\"\nfilename = %q\n", name)))
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", name)) {
			t.Errorf("DecodeMod() with filename %q = %v, want an error naming it", name, err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "x.pw.toml")
	mustWriteFile(t, path, "name = \"x\"\nfilename = \"../x.jar\"\n")
	if _, err := LoadMod(path); err == nil {
		t.Error("LoadMod() accepted a filename outside the folder")
	}
	for _, name := range []string{"x-1.0.jar", "sub/x-1.0.jar"} {
		if _, err := DecodeMod([]byte(fmt.Sprintf("name = \"x\"\nfilename = %q\n", name))); err != nil {
			t.Errorf("DecodeMod() rejected the file name %q: %v", name, err)
		}
	}
}

func TestGetDestFilePathStaysInTheFolderOfTheMetadataFile(t *testing.T) {
	for name, want := range map[string]string{
		"../../.bashrc": filepath.Join("pack", "mods", ".bashrc"),
		"sub/a.jar":     filepath.Join("pack", "mods", "sub", "a.jar"),
	} {
		mod := Mod{FileName: name}
		mod.SetMetaPath(filepath.Join("pack", "mods", "x.pw.toml"))
		if got := mod.GetDestFilePath(); got != want {
			t.Errorf("GetDestFilePath() with %q = %q, want %q", name, got, want)
		}
	}
}

func TestWritesReplaceTheFileInsteadOfWritingThroughALink(t *testing.T) {
	writers := map[string]func(dir string) (string, error){
		"pack": func(dir string) (string, error) {
			path := filepath.Join(dir, "pack.toml")
			viper.Set("pack-file", path)
			return path, Pack{Name: "x"}.Write()
		},
		"index": func(dir string) (string, error) {
			path := filepath.Join(dir, "index.toml")
			return path, Index{HashFormat: "sha256", indexFile: path}.Write()
		},
		"mod": func(dir string) (string, error) {
			path := filepath.Join(dir, "mods", "x.pw.toml")
			mod := Mod{Name: "x"}
			mod.SetMetaPath(path)
			_, _, err := mod.Write()
			return path, err
		},
	}
	old := viper.GetString("pack-file")
	t.Cleanup(func() { viper.Set("pack-file", old) })

	for name, write := range writers {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target")
		mustWriteFile(t, target, "precious")
		path := filepath.Join(dir, map[string]string{"pack": "pack.toml", "index": "index.toml", "mod": "mods/x.pw.toml"}[name])
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("can't make symlinks: %v", err)
		}

		if _, err := write(dir); err != nil {
			t.Fatalf("%s: write returned error: %v", name, err)
		}
		if data, _ := os.ReadFile(target); string(data) != "precious" {
			t.Errorf("%s: the file the link led to was overwritten: %q", name, data)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 || info.Size() == 0 {
			t.Errorf("%s: %s should be a file with what was written, got %v, %v", name, path, info, err)
		}
		entries, _ := os.ReadDir(filepath.Dir(path))
		for _, e := range entries {
			if strings.Contains(e.Name(), ".tmp-") {
				t.Errorf("%s: a temporary file %s was left behind", name, e.Name())
			}
		}
	}
}

func TestModWriteCreatesItsFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "folder", "x.pw.toml")
	mod := Mod{Name: "x"}
	mod.SetMetaPath(path)
	format, hash, err := mod.Write()
	if err != nil || format != "sha256" || hash == "" {
		t.Fatalf("Write() = %q, %q, %v", format, hash, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := GetHashImpl("sha256")
	h.Write(data)
	if got := h.HashToString(h.Sum(nil)); got != hash {
		t.Errorf("Write() returned the hash %s, but what it wrote has %s", hash, got)
	}
}

func metaIndex(t *testing.T, root string, files ...string) Index {
	t.Helper()
	idx := Index{packRoot: root, Files: IndexFiles{}}
	for _, f := range files {
		idx.Files[f] = &indexFile{File: f, MetaFile: true}
	}
	return idx
}

func TestFindModWithTheSameSlugInTwoFoldersIsNotAnyOfThem(t *testing.T) {
	root := t.TempDir()
	idx := metaIndex(t, root, "mods/x.pw.toml", "resourcepacks/x.pw.toml", "mods/y.pw.toml")

	for i := 0; i < 20; i++ { // a map's order changes between ranges
		if path, ok := idx.FindMod("x"); ok {
			t.Fatalf("FindMod(x) = %q, want it not found, as it is ambiguous", path)
		}
	}
	want := []string{filepath.Join(root, "mods", "x.pw.toml"), filepath.Join(root, "resourcepacks", "x.pw.toml")}
	if got := idx.FindMods("x.pw.toml"); !slices.Equal(got, want) {
		t.Errorf("FindMods(x.pw.toml) = %v, want %v", got, want)
	}
	if path, ok := idx.FindMod("y"); !ok || path != filepath.Join(root, "mods", "y.pw.toml") {
		t.Errorf("FindMod(y) = %q, %v", path, ok)
	}
	// A path says which is meant
	if path, ok := idx.FindMod(want[1]); !ok || path != want[1] {
		t.Errorf("FindMod(%q) = %q, %v, want that file", want[1], path, ok)
	}
}

func TestIndexRefreshFailsOnAnUnreadableIgnoreFile(t *testing.T) {
	dir := t.TempDir()
	idx := newRefreshIndex(t, dir)
	if err := os.Mkdir(filepath.Join(dir, IgnoreFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RefreshQuietly(); err == nil || !strings.Contains(err.Error(), IgnoreFile) {
		t.Errorf("RefreshQuietly() = %v, want an error naming %s", err, IgnoreFile)
	}
}

func TestIndexRefreshReadsAnIgnoreFileWithWindowsLineEndings(t *testing.T) {
	dir := t.TempDir()
	idx := newRefreshIndex(t, dir)
	mustWriteFile(t, filepath.Join(dir, IgnoreFile), "ignored/**\r\n*.tmp\r\n")
	mustWriteFile(t, filepath.Join(dir, "ignored", "a.txt"), "x")
	mustWriteFile(t, filepath.Join(dir, "config", "a.tmp"), "x")
	mustWriteFile(t, filepath.Join(dir, "config", "a.txt"), "x")
	if _, err := idx.RefreshQuietly(); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(mapKeys(idx.Files)); !slices.Equal(got, []string{"config/a.txt"}) {
		t.Errorf("the index has %v, want only config/a.txt", got)
	}
}

func mapKeys(files IndexFiles) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range files {
			if !yield(k) {
				return
			}
		}
	}
}

func TestIndexRefreshMatchesPatternsFromThePacksFolder(t *testing.T) {
	// A pack in a folder called packwiz, which no pattern may take for what is in the pack
	dir := filepath.Join(t.TempDir(), "packwiz", ".git", "pack")
	idx := newRefreshIndex(t, dir)
	mustWriteFile(t, filepath.Join(dir, IgnoreFile), "/only-here/*.txt\n")
	mustWriteFile(t, filepath.Join(dir, "packwiz"), "binary")
	mustWriteFile(t, filepath.Join(dir, "config", "packwiz", "a.json"), "{}")
	mustWriteFile(t, filepath.Join(dir, "config", "b.json"), "{}")
	mustWriteFile(t, filepath.Join(dir, "only-here", "c.txt"), "x")
	mustWriteFile(t, filepath.Join(dir, "sub", "only-here", "d.txt"), "x")
	if _, err := idx.RefreshQuietly(); err != nil {
		t.Fatal(err)
	}
	want := []string{"config/b.json", "config/packwiz/a.json", "sub/only-here/d.txt"}
	if got := slices.Sorted(mapKeys(idx.Files)); !slices.Equal(got, want) {
		t.Errorf("the index has %v, want %v", got, want)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func TestIndexRefreshStopsItsProgressBarWhenItFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	dir := t.TempDir()
	idx := newRefreshIndex(t, dir)
	mustWriteFile(t, filepath.Join(dir, "config", "a.json"), "{}")
	locked := filepath.Join(dir, "config", "locked.json")
	mustWriteFile(t, locked, "{}")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}

	var out lockedBuffer
	err := idx.refresh(mpb.New(mpb.WithOutput(&out)), func(string) {})
	if err == nil {
		t.Fatal("refresh() succeeded on a file it can't read")
	}
	written := out.Len()
	time.Sleep(400 * time.Millisecond)
	if out.Len() != written {
		t.Error("the progress bar is still being drawn after refresh() failed")
	}
}

func TestParseIndexWarnsOfAFileListedTwice(t *testing.T) {
	var idx Index
	var err error
	notices := notice.Collect(func() {
		idx, err = ParseIndex([]byte(`
[[files]]
file = "config/a.json"
hash = "1"

[[files]]
file = "config/a.json"
hash = "2"

[[files]]
file = "config/b.json"
alias = "x"

[[files]]
file = "config/b.json"
alias = "y"
`))
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := noticeTexts(notices); strings.Count(text, "config/a.json") != 1 || strings.Contains(text, "config/b.json") {
		t.Errorf("notices %q, want one for config/a.json only (different aliases are not a repeat)", text)
	}
	if got := idx.Files["config/a.json"].(*indexFile).Hash; got != "2" {
		t.Errorf("config/a.json has the hash %q, want the last entry's", got)
	}
}

func TestAnEmptyConfigEntryClaimsNothing(t *testing.T) {
	if EntryClaims("", "config", "config/a.json") || EntryClaims("", "", "config/a.json") {
		t.Error("an empty entry claims a file")
	}

	idx := Index{Files: IndexFiles{"config/a.json": &indexFile{File: "config/a.json"}}}
	mod := &Mod{Name: "m", ConfigFiles: &[]string{""}}
	pack := Pack{ConfigFiles: map[string][]string{ConfigOwnerPack: {""}}}
	tree, err := idx.ConfigFileTree([]*Mod{mod}, pack)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tree.Unclaimed, []string{"config/a.json"}) {
		t.Errorf("Unclaimed = %v, want the file nothing claims", tree.Unclaimed)
	}
	if len(tree.Mods) != 1 || !slices.Equal(tree.Mods[0].Missing, []string{""}) || len(tree.Owners) != 1 || !slices.Equal(tree.Owners[0].Missing, []string{""}) {
		t.Errorf("tree = %+v, want the empty entries to be ones that match no file", tree)
	}

	if mod.ClaimConfigFile("") || pack.ClaimConfigFile("neoforge", "") {
		t.Error("an empty path was claimed")
	}
	if _, ok := pack.ConfigFiles["neoforge"]; ok {
		t.Error("claiming nothing left an owner behind")
	}
}

func TestGetPackNameIsSafeInAFileName(t *testing.T) {
	for _, pack := range []Pack{{Name: "../../evil"}, {Name: "a/b", Version: "1"}, {Name: "a", Version: `..\x`}, {Name: "a\x00b"}} {
		name := pack.GetPackName()
		if strings.ContainsAny(name, "/\\\x00") {
			t.Errorf("GetPackName() = %q for %+v, which has a separator", name, pack)
		}
		if filepath.Base(name+".mrpack") != name+".mrpack" {
			t.Errorf("%q is not a file name", name)
		}
	}
}
