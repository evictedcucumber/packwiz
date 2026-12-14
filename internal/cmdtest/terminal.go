package cmdtest

import (
	"os"
	"testing"

	"github.com/evictedcucumber/packwiz/internal/ptytest"
)

// OpenTerminal opens a pseudo-terminal and returns its terminal end, the one a program would print to. The test is
// skipped where there isn't one to be had (as in some sandboxes) or off Linux.
func OpenTerminal(t *testing.T) *os.File {
	t.Helper()
	return ptytest.Open(t)
}
