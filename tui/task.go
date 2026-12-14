package tui

import (
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
)

// Work that takes more than a moment runs off the update loop as a tea.Cmd and comes back as a message. A worker is what a
// screen keeps of its running job. Messages carry the job's number, so a screen ignores those for other jobs (the app
// gives every message to every screen).

// backendLock lets one piece of work on the pack run at a time, whichever screen it is for: core's settings (viper) and the
// notice collector aren't safe to share between goroutines.
var backendLock sync.Mutex

// exclusive is a command that runs fn with the pack to itself, for what is read when a screen is shown rather than done on
// request.
func exclusive(fn func() tea.Msg) tea.Cmd {
	return func() tea.Msg {
		backendLock.Lock()
		defer backendLock.Unlock()
		return fn()
	}
}

// jobs numbers the work that is started, so that no two jobs have the same number, whichever screen starts them.
var jobs atomic.Int64

// jobResult is a job having finished, with the message it ended in.
type jobResult struct {
	job int64
	msg tea.Msg
}

// jobProgress is a job saying how far it has got. next is what to run to hear what it says after that.
type jobProgress struct {
	job  int64
	text string
	next tea.Cmd
}

// worker keeps track of the one job that a screen has running.
type worker struct {
	// job is the number of the job that is running, or 0 if there is none
	job int64
	// text says what it is doing, for the status line
	text string
}

// running is whether a job is in progress.
func (w *worker) running() bool { return w.job != 0 }

// start runs work off the update loop, and returns the command that delivers what it says as it goes and, in the end,
// what it returns. text is what to show while it runs; work can change it by calling progress, which never blocks it.
func (w *worker) start(text string, work func(progress func(string)) tea.Msg) tea.Cmd {
	job := jobs.Add(1)
	w.job, w.text = job, text

	// Progress is dropped if nobody is ready to hear it; the result never is.
	events := make(chan tea.Msg, 16)
	go func() {
		result := func() tea.Msg {
			say := func(text string) {
				select {
				case events <- jobProgress{job: job, text: text, next: listen(events)}:
				default:
				}
			}
			if !backendLock.TryLock() {
				say("Waiting for the other work on the pack to finish…")
				backendLock.Lock()
				say(text)
			}
			defer backendLock.Unlock()
			return work(say)
		}()
		events <- jobResult{job, result}
	}()
	return listen(events)
}

// listen waits for the next thing a job has to say.
func listen(events <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-events }
}

// receive takes the messages for the worker's job. mine is true for its progress and its result; result is the message the
// job ended in, and next is what to run to hear more progress.
func (w *worker) receive(msg tea.Msg) (result tea.Msg, next tea.Cmd, mine bool) {
	switch msg := msg.(type) {
	case jobProgress:
		if msg.job != w.job {
			return nil, nil, false
		}
		w.text = msg.text
		return nil, msg.next, true
	case jobResult:
		if msg.job != w.job {
			return nil, nil, false
		}
		w.job, w.text = 0, ""
		return msg.msg, nil, true
	}
	return nil, nil, false
}
