//go:build !windows

package modrinth

import (
	"syscall"
	"testing"
	"time"
)

func TestASecondInterruptDuringSetupCleansUpAndExits(t *testing.T) {
	exited := make(chan int, 1)
	old := exitProcess
	exitProcess = func(code int) { exited <- code }
	t.Cleanup(func() { exitProcess = old })

	cleaned := make(chan struct{}, 1)
	end := watchSetup(func() { cleaned <- struct{}{} })
	defer end()

	_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	select {
	case <-exited:
		t.Fatal("the first interrupt ended the setup")
	case <-time.After(100 * time.Millisecond):
	}
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	select {
	case code := <-exited:
		if code != 130 || len(cleaned) != 1 {
			t.Errorf("exited with %d after %d cleanups, want 130 after one", code, len(cleaned))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second interrupt didn't end the setup")
	}
}

func TestEndingTheSetupWatchTwiceIsHarmless(t *testing.T) {
	exited := make(chan int, 1)
	old := exitProcess
	exitProcess = func(code int) { exited <- code }
	t.Cleanup(func() { exitProcess = old })

	end := watchSetup(func() {})
	end()
	end()
	select {
	case <-exited:
		t.Error("a watcher that was ended still exited")
	case <-time.After(50 * time.Millisecond):
	}
}
