package notice

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/evictedcucumber/packwiz/internal/ui"
)

// These stand in for cmdtest's, which can't be imported here: cmdtest imports core, and core imports notice.

func setColor(t *testing.T, mode ui.Mode) {
	t.Helper()
	old := ui.SetMode(mode)
	t.Cleanup(func() { ui.SetMode(old) })
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	out := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		out <- buf.String()
	}()
	func() {
		defer func() {
			os.Stdout = old
			_ = w.Close()
		}()
		fn()
	}()
	return <-out
}
