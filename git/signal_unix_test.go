//go:build unix

package git

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/cmdtest"
)

func TestASignalDuringACommitPutsPackAndIndexBackAndExits(t *testing.T) {
	setUpRepo(t)
	p := setUpPack(t, "", "1.0.0")
	p.mod(t, "Sodium", core.ClientSide, "0.5.7")
	commit(t)

	p.mod(t, "Alpha", core.ClientSide, "1.0")
	p.mod(t, "Lithium", core.ServerSide, "0.12.0")
	wantPack, wantIndex := readPackFiles(t)

	// The hook holds the second commit until the test lets it go, so the signal arrives with the run under way
	signals := t.TempDir()
	reached, release := filepath.Join(signals, "reached"), filepath.Join(signals, "release")
	script := "#!/bin/sh\nif grep -q Lithium \"$1\"; then touch '" + reached + "'; while [ ! -e '" + release + "' ]; do sleep 0.02; done; fi\n"
	if err := os.WriteFile(filepath.Join(".git", "hooks", "commit-msg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	type exit struct {
		code        int
		pack, index []byte
	}
	exited := make(chan exit, 1)
	original := exitProcess
	t.Cleanup(func() { exitProcess = original })
	exitProcess = func(code int) {
		// Read before this returns: a real exit never does, so nothing writes after it
		pack, _ := os.ReadFile("pack.toml")
		index, _ := os.ReadFile("index.toml")
		exited <- exit{code, pack, index}
	}

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		cmdtest.CaptureStdout(t, func() { _ = runCommit(false) })
	}()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitFor("the second commit to start", func() bool { _, err := os.Stat(reached); return err == nil })
	// The run has registered for signals, which is what makes sending one to ourselves safe
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	// The files are put back only once the commit under way has finished, so it isn't made of what was put back
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-exited:
		if got.code != 130 {
			t.Errorf("exit code = %d, want 130", got.code)
		}
		if !bytes.Equal(got.pack, wantPack) {
			t.Errorf("pack.toml at exit = %q, want it as before the run: %q", got.pack, wantPack)
		}
		if !bytes.Equal(got.index, wantIndex) {
			t.Errorf("index.toml at exit = %q, want it as before the run: %q", got.index, wantIndex)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("exitProcess wasn't called")
	}
	<-finished
}
