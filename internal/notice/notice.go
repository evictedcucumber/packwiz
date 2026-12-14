// Package notice carries what the work of a command says along the way (a warning, a failed lookup carried on past). On
// the command line they print styled, as they happen; Collect runs work and returns them as plain text instead, for the
// TUI. Only these asides go through here, not a command's own output.
package notice

import (
	"fmt"
	"slices"
	"sync"

	"github.com/evictedcucumber/packwiz/internal/ui"
)

// Level is how a notice is to be taken, which is also how it is styled when it is printed.
type Level int

const (
	// Muted is chatter: what is being done now ("Finding dependencies..."), which says nothing that needs reading.
	Muted Level = iota
	// Info is something worth knowing that isn't wrong.
	Info
	// Warning is something that may not be what was wanted, but the work went on.
	Warning
	// Error is something that failed, which the work went on without.
	Error
	// Success is something that was done.
	Success
)

// style is how a level is printed.
func (l Level) style() ui.Style {
	switch l {
	case Info:
		return ui.Info
	case Warning:
		return ui.Warning
	case Error:
		return ui.Error
	case Success:
		return ui.Success
	}
	return ui.Muted
}

// Notice is something that was said.
type Notice struct {
	Level Level
	// Text is what was said, in plain text: no styling, whatever it was printed with.
	Text string
}

// collector is what collects the notices said while Collect runs work.
type collector struct {
	mu      sync.Mutex
	notices []Notice
}

var (
	// active is the stack of running Collects, the innermost (or latest started) last: it is what notices go to.
	active   []*collector
	activeMu sync.Mutex
)

func top() *collector {
	activeMu.Lock()
	defer activeMu.Unlock()
	if len(active) == 0 {
		return nil
	}
	return active[len(active)-1]
}

// Collect runs work and returns what it said instead of printing it. It can be nested: the inner call gets what is
// said inside it, and the outer one what is said around it. Calls on different goroutines may overlap, and each ends
// cleanly whatever the order, but notices go to the latest started one that is still running, so overlapping
// collections can take each other's notices; a notice said concurrently elsewhere is collected too.
func Collect(work func()) []Notice {
	c := &collector{}
	activeMu.Lock()
	active = append(active, c)
	activeMu.Unlock()
	defer func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		if i := slices.Index(active, c); i >= 0 {
			active = slices.Delete(active, i, i+1)
		}
	}()
	work()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.notices
}

// Collecting reports whether notices are being collected (the terminal isn't the work's to draw on), so work can skip
// progress bars.
func Collecting() bool { return top() != nil }

// Say says something at a level: it is printed, as a line of its own, or collected if that is what is being asked for.
// The text may have styling in it, to put emphasis on a part of it.
func Say(level Level, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if c := top(); c != nil {
		c.mu.Lock()
		c.notices = append(c.notices, Notice{Level: level, Text: ui.Strip(text)})
		c.mu.Unlock()
		return
	}
	level.style().Println(text)
}

func Mutedf(format string, args ...any)   { Say(Muted, format, args...) }
func Infof(format string, args ...any)    { Say(Info, format, args...) }
func Warnf(format string, args ...any)    { Say(Warning, format, args...) }
func Errorf(format string, args ...any)   { Say(Error, format, args...) }
func Successf(format string, args ...any) { Say(Success, format, args...) }
