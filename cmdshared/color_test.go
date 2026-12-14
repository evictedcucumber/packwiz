package cmdshared

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/cmdtest"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

func TestPromptYesNoStylesThePrompt(t *testing.T) {
	cmdtest.SetStdin(t, "y\ny\n")
	const prompt = "Would you like to add them? [Y/n]: "

	cmdtest.SetColor(t, ui.Never)
	plain := cmdtest.CaptureStdout(t, func() { PromptYesNo(prompt) })
	if want := prompt; plain != want {
		t.Errorf("output without colour = %q, want %q", plain, want)
	}

	cmdtest.SetColor(t, ui.Always)
	coloured := cmdtest.CaptureStdout(t, func() { PromptYesNo(prompt) })
	if want := ui.Prompt(prompt); coloured != want {
		t.Errorf("output with colour = %q, want %q", coloured, want)
	}
	if ui.Strip(coloured) != plain {
		t.Errorf("taking the colour out gives %q, want %q", ui.Strip(coloured), plain)
	}
}

func TestPromptYesNoStillReadsTheAnswerWhenColoured(t *testing.T) {
	cmdtest.SetStdin(t, "n\ny\n")
	cmdtest.SetColor(t, ui.Always)

	var first, second bool
	cmdtest.CaptureStdout(t, func() {
		first = PromptYesNo("First? [Y/n]: ")
		second = PromptYesNo("Second? [Y/n]: ")
	})
	if first || !second {
		t.Errorf("answers = %v, %v, want false, true: colour can't change what is read", first, second)
	}
}

func TestAddToZipReturnsWhatWentWrongAndSaysNothing(t *testing.T) {
	idx, _ := newTestIndex(t)
	exp := zip.NewWriter(&bytes.Buffer{})
	dl := core.CompletedDownload{
		Mod:   &core.Mod{Name: "Broken Mod", FileName: "broken.jar"},
		Error: errors.New("download failed"),
	}

	var err error
	out := cmdtest.CaptureStdout(t, func() { err = AddToZip(dl, NewZipArchive(exp), "overrides", &idx) })

	if err == nil || err.Error() != "Download of Broken Mod (broken.jar) failed: download failed" {
		t.Errorf("AddToZip() = %v, want it to say what failed", err)
	}
	if out != "" {
		t.Errorf("output = %q, want none: the caller lists the failures", out)
	}
}

// Export lists what went into the pack once it is done, so adding a file to it says nothing
func TestAddToZipSaysNothingWhenItAdds(t *testing.T) {
	idx, dir := newTestIndex(t)
	if err := os.MkdirAll(filepath.Join(dir, "mods"), 0755); err != nil {
		t.Fatalf("failed to create mods dir: %v", err)
	}
	mod := &core.Mod{Name: "Test Mod", FileName: "test.jar"}
	mod.SetMetaPath(filepath.Join(dir, "mods", "test.pw.toml"))
	exp := zip.NewWriter(&bytes.Buffer{})
	file, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		t.Fatalf("failed to create temp download file: %v", err)
	}

	var addErr error
	out := cmdtest.CaptureStdout(t, func() {
		addErr = AddToZip(core.CompletedDownload{Mod: mod, File: file}, NewZipArchive(exp), "overrides", &idx)
	})

	if addErr != nil {
		t.Errorf("AddToZip() = %v, want nil", addErr)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
}

func TestPrintDisclaimerIsAWarning(t *testing.T) {
	plain, coloured := cmdtest.AssertColourOnlyAdds(t, PrintDisclaimer)

	lines := strings.Split(strings.TrimSuffix(plain, "\n\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Disclaimer: ") {
		t.Fatalf("plain output = %q, want the disclaimer in two lines", plain)
	}
	for _, line := range lines {
		if want := ui.Warning.Sprint(line); !strings.Contains(coloured, want) {
			t.Errorf("output missing the warning %q:\n%q", want, coloured)
		}
	}
}
