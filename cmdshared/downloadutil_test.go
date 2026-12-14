package cmdshared

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/cmdtest"
	"github.com/evictedcucumber/packwiz/internal/notice"
)

// fakeDownloadSession is a minimal core.DownloadSession for testing
// ListManualDownloads without a real cache/network dependency.
type fakeDownloadSession struct {
	manual []core.ManualDownload
}

func (f fakeDownloadSession) GetManualDownloads() []core.ManualDownload   { return f.manual }
func (f fakeDownloadSession) StartDownloads() chan core.CompletedDownload { return nil }
func (f fakeDownloadSession) SaveIndex() error                            { return nil }

func TestListManualDownloadsNoneIsNoError(t *testing.T) {
	var err error
	out := cmdtest.CaptureStdout(t, func() { err = ListManualDownloads(fakeDownloadSession{}) })
	if err != nil {
		t.Errorf("ListManualDownloads() = %v, want nil with nothing to download by hand", err)
	}
	if out != "" {
		t.Errorf("output = %q, want nothing said when there is nothing to download", out)
	}
}

func TestListManualDownloadsFailsAndListsThemWithoutControlCharacters(t *testing.T) {
	cmdtest.SetViper(t, "cache.directory", t.TempDir())
	session := fakeDownloadSession{manual: []core.ManualDownload{{Name: "Bad\x1b[2JMod", FileName: "a.jar", URL: "https://example.invalid/a"}}}
	var err error
	out := cmdtest.CaptureStdout(t, func() { err = ListManualDownloads(session) })
	if err == nil {
		t.Error("ListManualDownloads() returned no error, want one so the export fails")
	}
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "BadMod") {
		t.Errorf("output = %q, want the names without their escape sequences", out)
	}
}

func newTestIndex(t *testing.T) (core.Index, string) {
	t.Helper()
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "index.toml")
	if err := os.WriteFile(indexPath, []byte("hash-format = \"sha256\"\n"), 0644); err != nil {
		t.Fatalf("failed to write index.toml fixture: %v", err)
	}
	idx, err := core.LoadIndex(indexPath)
	if err != nil {
		t.Fatalf("LoadIndex() returned error: %v", err)
	}
	return idx, dir
}

func TestAddToZipSuccess(t *testing.T) {
	idx, dir := newTestIndex(t)

	modDir := filepath.Join(dir, "mods")
	if err := os.MkdirAll(modDir, 0755); err != nil {
		t.Fatalf("failed to create mods dir: %v", err)
	}
	metaPath := filepath.Join(modDir, "test.pw.toml")

	content := []byte("jar file contents")
	tmpFile, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		t.Fatalf("failed to create temp download file: %v", err)
	}
	if _, err := tmpFile.Write(content); err != nil {
		t.Fatalf("failed to write temp download file: %v", err)
	}
	if _, err := tmpFile.Seek(0, 0); err != nil {
		t.Fatalf("failed to seek temp download file: %v", err)
	}

	mod := &core.Mod{Name: "Test Mod", FileName: "test.jar"}
	mod.SetMetaPath(metaPath)

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)

	dl := core.CompletedDownload{Mod: mod, File: tmpFile}
	if err := AddToZip(dl, NewZipArchive(exp), "overrides", &idx); err != nil {
		t.Fatalf("AddToZip() = %v, want nil", err)
	}
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("failed to read back zip: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("got %d files in zip, want 1", len(reader.File))
	}
	wantName := "overrides/mods/test.jar"
	if reader.File[0].Name != wantName {
		t.Errorf("zip entry name = %q, want %q", reader.File[0].Name, wantName)
	}

	rc, err := reader.File[0].Open()
	if err != nil {
		t.Fatalf("failed to open zip entry: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("failed to read zip entry: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("zip entry contents = %q, want %q", got, content)
	}
	if _, err := tmpFile.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("download file after AddToZip: Stat() error = %v, want os.ErrClosed (the file must be closed)", err)
	}
}

// tempDownload is an open file as a finished download leaves it.
func tempDownload(t *testing.T, content string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "download-*")
	if err != nil {
		t.Fatalf("failed to create temp download file: %v", err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatalf("failed to write temp download file: %v", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("failed to seek temp download file: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func assertClosed(t *testing.T, f *os.File) {
	t.Helper()
	if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Stat() error = %v, want os.ErrClosed (the download's file must be closed)", err)
	}
}

// failingArchive is an Archive that reads nothing and fails.
type failingArchive struct{}

func (failingArchive) Add(string, io.Reader) error { return errors.New("archive is full") }

func TestAddToZipFailsWhenTheDownloadFailedAndAddsNothing(t *testing.T) {
	idx, dir := newTestIndex(t)
	mod := &core.Mod{Name: "Broken Mod", FileName: "broken.jar"}
	mod.SetMetaPath(filepath.Join(dir, "mods", "broken.pw.toml"))
	cause := errors.New("download failed")
	file := tempDownload(t, "partial")

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	err := AddToZip(core.CompletedDownload{Mod: mod, Error: cause, File: file}, NewZipArchive(exp), "overrides", &idx)
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "Broken Mod") {
		t.Errorf("AddToZip() = %v, want an error naming the mod and wrapping the download's", err)
	}
	if got := zipContents(t, &buf); len(got) != 0 {
		t.Errorf("zip contents = %v, want nothing from a failed download", got)
	}
	assertClosed(t, file)
}

func TestAddToZipFailsWhenThereIsNoFile(t *testing.T) {
	idx, _ := newTestIndex(t)
	err := AddToZip(core.CompletedDownload{Mod: &core.Mod{Name: "Empty Mod"}}, NewZipArchive(zip.NewWriter(&bytes.Buffer{})), "", &idx)
	if err == nil || !strings.Contains(err.Error(), "Empty Mod") {
		t.Errorf("AddToZip() = %v, want an error naming the mod when it has neither a file nor an error", err)
	}
}

func TestAddToZipClosesTheFileAndFailsWhenTheArchiveFails(t *testing.T) {
	idx, dir := newTestIndex(t)
	mod := &core.Mod{Name: "Test Mod", FileName: "test.jar"}
	mod.SetMetaPath(filepath.Join(dir, "mods", "test.pw.toml"))
	file := tempDownload(t, "jar")

	err := AddToZip(core.CompletedDownload{Mod: mod, File: file}, failingArchive{}, "", &idx)
	if err == nil || !strings.Contains(err.Error(), "archive is full") {
		t.Errorf("AddToZip() = %v, want the archive's error", err)
	}
	assertClosed(t, file)
}

func TestAddToZipClosesTheFileWhenItsPathIsOutsideThePack(t *testing.T) {
	idx, _ := newTestIndex(t)
	mod := &core.Mod{Name: "Test Mod", FileName: "../../escape.jar"}
	mod.SetMetaPath(filepath.Join(t.TempDir(), "mods", "test.pw.toml"))
	file := tempDownload(t, "jar")

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	err := AddToZip(core.CompletedDownload{Mod: mod, File: file}, NewZipArchive(exp), "", &idx)
	_ = exp.Close()
	if err == nil {
		t.Error("AddToZip() = nil, want an error for a file whose path can't be resolved in the pack")
	}
	if got := zipContents(t, &buf); len(got) != 0 {
		t.Errorf("zip contents = %v, want nothing", got)
	}
	assertClosed(t, file)
}

func TestAddToZipSaysTheDownloadsWarnings(t *testing.T) {
	idx, dir := newTestIndex(t)
	mod := &core.Mod{Name: "Test Mod", FileName: "test.jar"}
	mod.SetMetaPath(filepath.Join(dir, "mods", "test.pw.toml"))
	dl := core.CompletedDownload{Mod: mod, File: tempDownload(t, "jar"), Warnings: []error{errors.New("hash was odd")}}

	var err error
	var out string
	notices := notice.Collect(func() {
		out = cmdtest.CaptureStdout(t, func() {
			err = AddToZip(dl, NewZipArchive(zip.NewWriter(&bytes.Buffer{})), "", &idx)
		})
	})
	if err != nil {
		t.Fatalf("AddToZip() = %v, want nil", err)
	}
	if len(notices) != 1 || !strings.Contains(notices[0].Text, "Test Mod") || !strings.Contains(notices[0].Text, "hash was odd") {
		t.Errorf("notices = %v, want one warning naming the mod and the warning", notices)
	}
	if out != "" {
		t.Errorf("output = %q, want the warning collected rather than printed", out)
	}
}

func TestAddNonMetafileOverrides(t *testing.T) {
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "index.toml")

	if err := os.WriteFile(filepath.Join(dir, "config.txt"), []byte("config contents"), 0644); err != nil {
		t.Fatalf("failed to write config fixture: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "mods"), 0755); err != nil {
		t.Fatalf("failed to create mods dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mods", "foo.pw.toml"), []byte("name = \"Foo\"\n"), 0644); err != nil {
		t.Fatalf("failed to write metafile fixture: %v", err)
	}

	if err := os.WriteFile(indexPath, []byte(`hash-format = "sha256"

[[files]]
file = "config.txt"
hash = "irrelevant"

[[files]]
file = "mods/foo.pw.toml"
hash = "irrelevant"
metafile = true
`), 0644); err != nil {
		t.Fatalf("failed to write index.toml fixture: %v", err)
	}

	idx, err := core.LoadIndex(indexPath)
	if err != nil {
		t.Fatalf("LoadIndex() returned error: %v", err)
	}

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	if err := AddNonMetafileOverrides(&idx, NewZipArchive(exp)); err != nil {
		t.Fatalf("AddNonMetafileOverrides() returned error: %v", err)
	}
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("failed to read back zip: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("got %d files in zip, want 1 (only the non-metafile entry)", len(reader.File))
	}
	wantName := "overrides/config.txt"
	if reader.File[0].Name != wantName {
		t.Errorf("zip entry name = %q, want %q", reader.File[0].Name, wantName)
	}
}

func TestPrintDisclaimerWarnsAboutLicensesAndModrinthMetadata(t *testing.T) {
	out := cmdtest.CaptureStdout(t, PrintDisclaimer)
	for _, want := range []string{"comply with ALL the licenses", "overrides/", "Modrinth metadata"} {
		if !strings.Contains(out, want) {
			t.Errorf("PrintDisclaimer() output = %q, want it to contain %q", out, want)
		}
	}
}

// zipContents reads back what is in a zip: each entry's name and what it holds.
func zipContents(t *testing.T, buf *bytes.Buffer) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("failed to read back zip: %v", err)
	}
	contents := map[string]string{}
	for _, f := range reader.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("failed to open %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("failed to read %s: %v", f.Name, err)
		}
		contents[f.Name] = string(data)
	}
	return contents
}

func docIndex(t *testing.T, dir string) core.Index {
	t.Helper()
	indexPath := filepath.Join(dir, "index.toml")
	if err := os.WriteFile(indexPath, []byte("hash-format = \"sha256\"\n"), 0644); err != nil {
		t.Fatalf("failed to write index.toml fixture: %v", err)
	}
	idx, err := core.LoadIndex(indexPath)
	if err != nil {
		t.Fatalf("LoadIndex() returned error: %v", err)
	}
	return idx
}

func TestAddDocOverridesSavesTheReadmeLicenseAndChangelogTheIndexDoesNotList(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"README.md":    "about the pack",
		"LICENSE":      "the terms",
		"CHANGELOG.md": "what changed",
		// Not among them: the list of mods is made from the pack, and the rest are the pack's own business
		"MODS.md":   "- Sodium",
		"notes.txt": "mine",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
	}
	idx := docIndex(t, dir)

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	if err := AddDocOverrides(&idx, NewZipArchive(exp)); err != nil {
		t.Fatalf("AddDocOverrides() returned error: %v", err)
	}
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	want := map[string]string{
		"overrides/README.md":    "about the pack",
		"overrides/LICENSE":      "the terms",
		"overrides/CHANGELOG.md": "what changed",
	}
	if got := zipContents(t, &buf); !reflect.DeepEqual(got, want) {
		t.Errorf("zip contents = %v, want %v", got, want)
	}
}

func TestAddDocOverridesSavesOnlyWhatThePackHas(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "LICENSE"), []byte("the terms"), 0644); err != nil {
		t.Fatalf("failed to write LICENSE: %v", err)
	}
	// A folder with the name of one isn't it, and isn't an error
	if err := os.Mkdir(filepath.Join(dir, "README.md"), 0755); err != nil {
		t.Fatalf("failed to make a folder: %v", err)
	}
	idx := docIndex(t, dir)

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	var err error
	out := cmdtest.CaptureStdout(t, func() { err = AddDocOverrides(&idx, NewZipArchive(exp)) })
	if err != nil {
		t.Fatalf("AddDocOverrides() returned error: %v", err)
	}
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}

	if got, want := zipContents(t, &buf), map[string]string{"overrides/LICENSE": "the terms"}; !reflect.DeepEqual(got, want) {
		t.Errorf("zip contents = %v, want %v", got, want)
	}
	if out != "" {
		t.Errorf("output = %q, want nothing said about the files the pack doesn't have", out)
	}
}

func TestAddNonMetafilesRefusesALinkOutsideThePackAndGoesOnWithTheRest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0644); err != nil {
		t.Fatalf("failed to write the file outside: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real.txt"), []byte("real"), 0644); err != nil {
		t.Fatalf("failed to write real.txt: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak.txt")); err != nil {
		t.Fatalf("Symlink() returned error: %v", err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "folder")); err != nil {
		t.Fatalf("Symlink() returned error: %v", err)
	}
	if err := os.Symlink("real.txt", filepath.Join(dir, "inside.txt")); err != nil {
		t.Fatalf("Symlink() returned error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.toml"), []byte(`hash-format = "sha256"

[[files]]
file = "leak.txt"
hash = "x"

[[files]]
file = "folder/secret.txt"
hash = "x"

[[files]]
file = "inside.txt"
hash = "x"

[[files]]
file = "real.txt"
hash = "x"
`), 0644); err != nil {
		t.Fatalf("failed to write index.toml: %v", err)
	}
	idx, err := core.LoadIndex(filepath.Join(dir, "index.toml"))
	if err != nil {
		t.Fatalf("LoadIndex() returned error: %v", err)
	}

	var buf bytes.Buffer
	exp := zip.NewWriter(&buf)
	err = AddNonMetafiles(&idx, NewZipArchive(exp), "", nil)
	if err := exp.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "leak.txt") || !strings.Contains(err.Error(), "folder/secret.txt") {
		t.Errorf("AddNonMetafiles() = %v, want an error for each link that leads outside the pack", err)
	}
	want := map[string]string{"real.txt": "real", "inside.txt": "real"}
	if got := zipContents(t, &buf); !reflect.DeepEqual(got, want) {
		t.Errorf("zip contents = %v, want %v", got, want)
	}
}
