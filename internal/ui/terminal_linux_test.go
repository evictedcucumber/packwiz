//go:build linux

package ui

import (
	"os"
	"testing"

	"github.com/evictedcucumber/packwiz/internal/ptytest"
)

// stdoutIsTerminal makes os.Stdout a terminal for the duration of the test.
func stdoutIsTerminal(t *testing.T) {
	t.Helper()
	slave := ptytest.Open(t)
	old := os.Stdout
	os.Stdout = slave
	t.Cleanup(func() { os.Stdout = old })
}

func TestAutoColoursATerminal(t *testing.T) {
	stdoutIsTerminal(t)
	setMode(t, Auto)
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")

	if !Enabled() {
		t.Fatal("Enabled() = false for a terminal, want true")
	}
	if got, want := Error.Sprint("x"), "\x1b[31mx\x1b[0m"; got != want {
		t.Errorf("Sprint() = %q, want %q", got, want)
	}
}

func TestAutoRespectsNoColor(t *testing.T) {
	stdoutIsTerminal(t)
	setMode(t, Auto)
	t.Setenv("TERM", "xterm-256color")

	t.Setenv("NO_COLOR", "1")
	if Enabled() {
		t.Error("Enabled() = true with NO_COLOR set, want false")
	}
	// An empty NO_COLOR doesn't count: https://no-color.org asks for it to be ignored when it isn't set to something
	t.Setenv("NO_COLOR", "")
	if !Enabled() {
		t.Error("Enabled() = false with NO_COLOR empty, want true")
	}
}

func TestAutoRespectsDumbTerminal(t *testing.T) {
	stdoutIsTerminal(t)
	setMode(t, Auto)
	t.Setenv("NO_COLOR", "")

	t.Setenv("TERM", "dumb")
	if Enabled() {
		t.Error("Enabled() = true with TERM=dumb, want false")
	}
}

func TestNeverBeatsATerminal(t *testing.T) {
	stdoutIsTerminal(t)
	setMode(t, Never)
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")

	if Enabled() {
		t.Error("Enabled() = true with the mode Never, want false")
	}
}

// A command prints to two streams, and each is a terminal or not on its own.
func TestAutoDecidesForEachStreamOnItsOwn(t *testing.T) {
	setMode(t, Auto)
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	terminal := ptytest.Open(t)
	_, pipe, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	if !EnabledFor(terminal) {
		t.Error("EnabledFor(terminal) = false, want true")
	}
	if EnabledFor(pipe) {
		t.Error("EnabledFor(pipe) = true, want false")
	}

	t.Run("stdout is the terminal", func(t *testing.T) {
		old := os.Stdout
		os.Stdout = terminal
		t.Cleanup(func() { os.Stdout = old })

		if got, want := Error.Sprint("x"), "\x1b[31mx\x1b[0m"; got != want {
			t.Errorf("for stdout: Sprint() = %q, want %q", got, want)
		}
		if got := Error.For(pipe).Sprint("x"); got != "x" {
			t.Errorf("for a pipe while stdout is a terminal: Sprint() = %q, want it plain", got)
		}
	})

	t.Run("stdout is a pipe", func(t *testing.T) {
		old := os.Stdout
		os.Stdout = pipe
		t.Cleanup(func() { os.Stdout = old })

		if got := Error.Sprint("x"); got != "x" {
			t.Errorf("for stdout: Sprint() = %q, want it plain", got)
		}
		if got, want := Error.For(terminal).Sprint("x"), "\x1b[31mx\x1b[0m"; got != want {
			t.Errorf("for a terminal while stdout is a pipe: Sprint() = %q, want %q", got, want)
		}
	})
}
