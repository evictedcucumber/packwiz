//go:build !linux

package ptytest

import (
	"os"
	"testing"
)

// Open skips the test: a pseudo-terminal is only opened on Linux.
func Open(t *testing.T) *os.File {
	t.Helper()
	t.Skip("pseudo-terminals are only opened on Linux")
	return nil
}
