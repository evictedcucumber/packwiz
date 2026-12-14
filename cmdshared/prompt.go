package cmdshared

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"io"
	"os"
	"strings"
)

var (
	stdinReader *bufio.Reader
	// stdinFile is what stdinReader reads from, so that a replaced os.Stdin (as tests do) gets a reader of its own
	stdinFile *os.File
)

// stdin returns the reader every prompt shares: a reader per prompt would buffer ahead and drop piped-in answers to
// later prompts.
func stdin() *bufio.Reader {
	if stdinReader == nil || stdinFile != os.Stdin {
		stdinFile = os.Stdin
		stdinReader = bufio.NewReader(os.Stdin)
	}
	return stdinReader
}

// PromptYesNo asks a yes or no question, where no answer is yes.
func PromptYesNo(prompt string) bool {
	return PromptYesNoDefault(prompt, true)
}

// PromptYesNoDefault asks a yes or no question, where no answer is def. It accepts y, yes, n and no in any case and asks
// again for anything else, so a typo is never taken for an answer. At the end of the input it returns false, the safe
// answer, as there is nobody to ask.
func PromptYesNoDefault(prompt string, def bool) bool {
	for {
		fmt.Print(ui.Prompt(prompt))
		answer, err := stdin().ReadString('\n')
		// The last answer of piped input needn't end in a newline (printf 'y'); only having no answer at all is a failure
		if err != nil && answer == "" {
			if !errors.Is(err, io.EOF) {
				ui.Error.For(os.Stderr).Printf("Failed to prompt user: %v\n", err)
			}
			fmt.Println()
			return false
		}

		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		ui.Warning.For(os.Stderr).Println("Please answer y or n.")
	}
}

// ReadLine reads a line of what is typed, without its line break, from the reader the prompts read from. At the end of
// what there is to read, it returns io.EOF with whatever was left.
func ReadLine() (string, error) {
	line, err := stdin().ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}
