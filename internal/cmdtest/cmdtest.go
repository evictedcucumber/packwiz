// Package cmdtest provides helpers shared by the command packages' tests, which call Run() directly in a temp
// directory and capture real stdout rather than driving cobra's Execute(). Output is captured through a pipe, so it is
// plain text unless a test calls SetColor.
package cmdtest

import (
	"bytes"
	"io"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"github.com/spf13/viper"
)

// Chdir creates a fresh temp directory and changes the test's working directory into it, restoring the original on
// cleanup.
func Chdir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

// capture redirects *stream (os.Stdout or os.Stderr) to a pipe while fn runs and returns what was written to it. The
// stream is restored even if fn panics or calls t.Fatal, and output is drained concurrently so fn can't deadlock by
// filling the pipe.
func capture(t *testing.T, stream **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	old := *stream
	*stream = w

	outC := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		outC <- buf.String()
	}()

	func() {
		defer func() {
			*stream = old
			_ = w.Close()
		}()
		fn()
	}()
	return <-outC
}

// CaptureStdout redirects os.Stdout for the duration of fn and returns everything written to it.
func CaptureStdout(t *testing.T, fn func()) string {
	t.Helper()
	return capture(t, &os.Stdout, fn)
}

// CaptureStderr is CaptureStdout for os.Stderr.
func CaptureStderr(t *testing.T, fn func()) string {
	t.Helper()
	return capture(t, &os.Stderr, fn)
}

// SetColor sets when output is coloured for the duration of the test, restoring the previous mode on cleanup. Captured
// output is only coloured with ui.Always.
func SetColor(t *testing.T, mode ui.Mode) {
	t.Helper()
	old := ui.SetMode(mode)
	t.Cleanup(func() { ui.SetMode(old) })
}

// progressBar matches what refreshing an index draws: a bar that is redrawn in place with cursor movements, and that
// shows how long it has taken, so it is different from one run to the next.
var progressBar = regexp.MustCompile(`(?m)^(?:\x1b\[1A\x1b\[J)?Refreshing index\.\.\..*\n`)

// WithoutProgress removes the progress bar of refreshing an index from captured output, leaving what a test can compare.
func WithoutProgress(output string) string {
	return progressBar.ReplaceAllString(output, "")
}

// AssertColourOnlyAdds runs fn plain and coloured, checks the coloured output has colour and that ui.Strip of it equals
// the plain output, and returns both (without the progress bar). fn must print the same each run.
func AssertColourOnlyAdds(t *testing.T, fn func()) (plain, coloured string) {
	t.Helper()
	SetColor(t, ui.Never)
	plain = WithoutProgress(CaptureStdout(t, fn))
	if ui.Strip(plain) != plain {
		t.Errorf("output has colour with colour off: %q", plain)
	}

	SetColor(t, ui.Always)
	coloured = WithoutProgress(CaptureStdout(t, fn))
	if coloured == plain {
		t.Errorf("output has no colour with colour on: %q", coloured)
	}
	if stripped := ui.Strip(coloured); stripped != plain {
		t.Errorf("taking the colour out of the coloured output doesn't give the plain output\nplain:    %q\nstripped: %q", plain, stripped)
	}
	return plain, coloured
}

// SetStdin makes os.Stdin read input for the duration of the test, so that
// prompts (cmdshared.PromptYesNo) are answered from it, one line each.
func SetStdin(t *testing.T, input string) {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatalf("failed to create stdin file: %v", err)
	}
	if _, err := f.WriteString(input); err != nil {
		t.Fatalf("failed to write stdin file: %v", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("failed to rewind stdin file: %v", err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		_ = f.Close()
	})
}

// WritePackFile writes pack.toml in the current directory (use Chdir first) and points viper's "pack-file" at it for
// the test. core.LoadPack merges [options] into viper's global config irreversibly, so a test that round-trips an
// [options] value should call viper.Reset() before this (not done here, as it would drop the flag bindings other
// commands rely on).
func WritePackFile(t *testing.T, pack core.Pack) {
	t.Helper()
	SetViper(t, "pack-file", "pack.toml")

	if err := pack.Write(); err != nil {
		t.Fatalf("failed to write pack.toml fixture: %v", err)
	}
}

// restoreViper puts a key back after a test set it. viper has no Unset, but an override of nil is skipped when a key
// is looked up, so clearing the override lets any default, config value, flag or environment variable show through
// again; and if the key then reads differently from before, it had been overridden already (a test inside another's
// SetViper), so that value is set back.
func restoreViper(key string, old any) {
	viper.Set(key, nil)
	if !reflect.DeepEqual(viper.Get(key), old) {
		viper.Set(key, old)
	}
}

// SetViper sets a viper key for the duration of the test, restoring its previous state on cleanup. Use SetViperBool
// for boolean flags.
func SetViper(t *testing.T, key string, value string) {
	t.Helper()
	old := viper.Get(key)
	viper.Set(key, value)
	t.Cleanup(func() { restoreViper(key, old) })
}

// SetViperBool sets a boolean viper key for the duration of the test, restoring its previous state on cleanup.
func SetViperBool(t *testing.T, key string, value bool) {
	t.Helper()
	old := viper.Get(key)
	viper.Set(key, value)
	t.Cleanup(func() { restoreViper(key, old) })
}
