package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreSavedPutsBackWhatWasThereAndRemovesWhatWasNot(t *testing.T) {
	dir := t.TempDir()
	existing, created := filepath.Join(dir, "existing.toml"), filepath.Join(dir, "created.toml")
	for _, p := range []string{existing, created} {
		if err := os.WriteFile(p, []byte("changed"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	err := restoreSaved([]savedFile{
		{path: existing, data: []byte("before"), exists: true},
		{path: created},
		{path: filepath.Join(dir, "never-written.toml")},
	})
	if err != nil {
		t.Fatalf("restoreSaved() returned error: %v", err)
	}
	if data, _ := os.ReadFile(existing); string(data) != "before" {
		t.Errorf("existing file = %q, want it put back", data)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Errorf("a file that didn't exist before was left behind: %v", err)
	}
}
