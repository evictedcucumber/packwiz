package cmdshared

import (
	"testing"

	"github.com/evictedcucumber/packwiz/internal/cmdtest"
)

// Piped-in input answers every prompt of a command, so one prompt must not use up the answers to the ones after it
func TestPromptYesNoReadsOneAnswerPerLine(t *testing.T) {
	cmdtest.SetStdin(t, "y\nn\n\nno\nYes\n  N  \n")

	for i, want := range []bool{true, false, true, false, true, false} {
		if got := PromptYesNo("Continue? "); got != want {
			t.Errorf("answer %d: PromptYesNo() = %v, want %v", i+1, got, want)
		}
	}
}

func TestPromptYesNoAcceptsLastAnswerWithoutNewline(t *testing.T) {
	cmdtest.SetStdin(t, "y\nn") // as printf 'y\nn' pipes it

	if !PromptYesNo("First? ") {
		t.Error("PromptYesNo() = false, want true for the first answer")
	}
	if PromptYesNo("Second? ") {
		t.Error("PromptYesNo() = true, want false for the last answer, which has no newline")
	}
}

// A replaced os.Stdin must be read from, not the leftovers of the one before it
func TestPromptYesNoReadsFromReplacedStdin(t *testing.T) {
	cmdtest.SetStdin(t, "n\nn\n")
	if PromptYesNo("First? ") {
		t.Fatal("PromptYesNo() = true, want false for the first answer")
	}

	cmdtest.SetStdin(t, "y\n")
	if !PromptYesNo("Second? ") {
		t.Error("PromptYesNo() = false, want the answer of the new stdin rather than the old one's leftover")
	}
}

func TestPromptYesNoDefaultAcceptsOnlyYesAndNo(t *testing.T) {
	for _, tc := range []struct {
		answer string
		def    bool
		want   bool
	}{
		{"\n", false, false}, {"y\n", false, true}, {"YES\n", false, true}, {"No\n", false, false},
		{"\n", true, true}, {"n\n", true, false}, {"nope\ny\n", true, true}, {"maybe\nn\n", true, false},
		{"yy\nyes\n", false, true},
		// A typo is never an answer, and with nothing left to read the answer is the safe one, whatever the default
		{"maybe\n", true, false}, {"", true, false}, {"", false, false},
	} {
		cmdtest.SetStdin(t, tc.answer)
		var got bool
		cmdtest.CaptureStderr(t, func() {
			cmdtest.CaptureStdout(t, func() { got = PromptYesNoDefault("Sure? [y/N]", tc.def) })
		})
		if got != tc.want {
			t.Errorf("PromptYesNoDefault() with default %v answered %q = %v, want %v", tc.def, tc.answer, got, tc.want)
		}
	}
}

func TestReadLineReadsWhatPromptsLeave(t *testing.T) {
	cmdtest.SetStdin(t, "y\nstart\r\nlast")
	cmdtest.CaptureStdout(t, func() { PromptYesNo("Sure?") })
	for _, want := range []string{"start", "last"} {
		if got, _ := ReadLine(); got != want {
			t.Errorf("ReadLine() = %q, want %q", got, want)
		}
	}
	if _, err := ReadLine(); err == nil {
		t.Error("ReadLine() at the end returned no error")
	}
}
