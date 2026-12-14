package cmdtest

import (
	"fmt"
	"os"
	"testing"

	"github.com/spf13/viper"
)

func TestCaptureRestoresStdoutAfterAPanic(t *testing.T) {
	old := os.Stdout
	func() {
		defer func() { _ = recover() }()
		CaptureStdout(t, func() { panic("boom") })
	}()
	if os.Stdout != old {
		t.Error("os.Stdout was left as the dead pipe")
	}
}

// setViperRuns makes each run's key new, as viper has no way to take back the default a run sets.
var setViperRuns int

func TestSetViperLeavesNoOverrideBehind(t *testing.T) {
	setViperRuns++
	key := fmt.Sprintf("cmdtest-restore-key-%d", setViperRuns)
	t.Run("set", func(t *testing.T) { SetViper(t, key, "x") })
	if viper.IsSet(key) {
		t.Fatal("the key is still set after the test")
	}
	viper.SetDefault(key, "default")
	t.Cleanup(func() { viper.Set(key, nil) })
	if got := viper.GetString(key); got != "default" {
		t.Errorf("got %q, want the default to show through", got)
	}
	t.Run("nested", func(t *testing.T) {
		SetViper(t, key, "outer")
		t.Run("inner", func(t *testing.T) { SetViper(t, key, "inner") })
		if got := viper.GetString(key); got != "outer" {
			t.Errorf("got %q after the inner test, want outer", got)
		}
	})
	if got := viper.GetString(key); got != "default" {
		t.Errorf("got %q after the test, want the default", got)
	}
}
