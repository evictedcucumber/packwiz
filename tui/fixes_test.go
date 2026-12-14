package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// lockProbe is the pack's backend that says whether the pack was the work's alone while each of its changes ran.
type lockProbe struct {
	packBackend
	held *[]bool
}

func (p lockProbe) probe() {
	free := backendLock.TryLock()
	if free {
		backendLock.Unlock()
	}
	*p.held = append(*p.held, !free)
}

func (p lockProbe) relate(owners []owner, entries []string) (relateResult, error) {
	p.probe()
	return p.packBackend.relate(owners, entries)
}

func (p lockProbe) unrelate(o owner, entries []string) error {
	p.probe()
	return p.packBackend.unrelate(o, entries)
}

func (p lockProbe) refresh() ([]string, error) {
	p.probe()
	return p.packBackend.refresh()
}

func TestConfigChangesAreMadeWithThePackToItself(t *testing.T) {
	setUpPack(t)
	var held []bool
	s := configOn(t, lockProbe{held: &held})

	_, cmd := s.startRefresh()
	cmd()
	picker := newPicker([]string{"config/orphan.json"}, s.data.owners, s.data.configDir)
	picker.chosen[s.data.owners[0].key()] = true
	_, cmd = s.startRelate(picker)
	cmd()
	_, cmd = s.startUnrelate(&unrelatePrompt{owner: s.data.owners[0], entries: []string{"config/orphan.json"}})
	cmd()

	if len(held) != 3 {
		t.Fatalf("the backend was called %d times, want 3", len(held))
	}
	for i, h := range held {
		if !h {
			t.Errorf("change %d ran without the lock on the pack, which other screens' work could be using", i+1)
		}
	}
}

func TestJobSaysItIsWaitingForTheLock(t *testing.T) {
	backendLock.Lock()
	var w worker
	cmd := w.start("Doing it…", func(func(string)) tea.Msg { return resultMsg("done") })
	first := cmd()
	res, next, mine := w.receive(first)
	if !mine || res != nil || !strings.HasPrefix(w.text, "Waiting for") {
		t.Fatalf("while the pack is in use the job says %q (mine %v), want it to say it is waiting", w.text, mine)
	}
	backendLock.Unlock()
	for range 100 {
		res, next, _ = w.receive(next())
		if res != nil {
			break
		}
		if next == nil {
			t.Fatal("the job ended with no result")
		}
	}
	if res != resultMsg("done") {
		t.Errorf("the job ended in %#v, want its result", res)
	}
}

func TestTidyKeepsStylingAndRemovesWhatCouldMoveTheCursor(t *testing.T) {
	styled := ui.Bold.Sprint("bold") + " plain"
	if got := tidy(styled); got != styled {
		t.Errorf("tidy(%q) = %q, want it left as it is", styled, got)
	}
	hostile := "a\nb\tc\x1b[2Jd\x1b]0;title\x07e\x1b[1mf\x1b[0m\x07\r"
	got := tidy(hostile)
	if want := "a b cde\x1b[1mf\x1b[0m "; got != want {
		t.Errorf("tidy(%q) = %q, want %q", hostile, got, want)
	}
	for in, want := range map[string]string{
		"a\x1b[>4;2mb":          "ab",
		"a\x1b[?1mb":            "ab",
		"a\x1b[1$mb":            "ab",
		"a\x1b[38:5:1mb":        "a\x1b[38:5:1mb",
		"evil\u202egpj.jar":     "evilgpj.jar",
		"a\u2066b\u2069\u200fc": "abc",
		"👩\u200d💻":              "👩\u200d💻",
	} {
		if got := tidy(in); got != want {
			t.Errorf("tidy(%q) = %q, want %q", in, got, want)
		}
	}
	if strings.ContainsAny(clip("x\ny", 10), "\n") {
		t.Error("clip left a line break in a line")
	}
}

func TestStatusIsOneLineHoweverManyTheErrorHas(t *testing.T) {
	st := errorStatus(errors.New("first\nsecond\x1b[2J"))
	if out := st.render(); strings.ContainsAny(ansi.Strip(out), "\n\x1b") || !strings.Contains(out, "first second") {
		t.Errorf("a multi-line error is drawn as %q, want one line", out)
	}
}

func TestInputShowsItsEndWhenItIsTooLong(t *testing.T) {
	var in input
	in.insert("abcdefghijklmnopqrstuvwxyz")
	if got := in.fit(10); ansi.StringWidth(got) != 10 || !strings.HasSuffix(got, "xyz") || !strings.HasPrefix(got, "…") {
		t.Errorf("fit(10) = %q, want the end of the text with an ellipsis before it", got)
	}
	if got := in.fit(40); got != in.String() {
		t.Errorf("fit(40) = %q, want text that fits left as it is", got)
	}
}

// shiftingRelease works out a different release each time after the first, as one does when the pack changes meanwhile.
type shiftingRelease struct {
	*fakeRelease
	loaded int
}

func (f *shiftingRelease) loadRelease(version string) (releaseData, error) {
	f.loaded++
	data, err := f.fakeRelease.loadRelease(version)
	if f.loaded > 1 {
		data.preview.Release.Version = "9.9.9"
	}
	return data, err
}

func TestReleaseRefusesWhenTheReleaseIsNotWhatWasConfirmed(t *testing.T) {
	f := &shiftingRelease{fakeRelease: newFakeRelease()}
	s := releaseOn(t, f)
	press(t, s, "r", "y")
	if len(f.releases) != 0 {
		t.Errorf("a release was made: %v, want none, as 1.1.0 was asked about and 9.9.9 is what it is now", f.releases)
	}
	if got := statusOf(s); !strings.Contains(got, "1.1.0") || !strings.Contains(got, "nothing was released") {
		t.Errorf("the status line is %q, want it to say the release isn't what was asked about", got)
	}
}

func TestReleaseKeepsTheVersionThatWasChosenWhenReleasingFails(t *testing.T) {
	f := newFakeRelease()
	f.releaseErr = errors.New("tag exists")
	s := releaseOn(t, f)
	s.version = "2.0.0"
	press(t, s, "r", "y")
	if s.version != "2.0.0" {
		t.Errorf("the version is %q after a failed release, want the one that was chosen kept", s.version)
	}
	if got := statusOf(s); !strings.Contains(got, "tag exists") {
		t.Errorf("the status line is %q, want the error", got)
	}
}

func TestReleaseShowsWhatCommittingSaid(t *testing.T) {
	f := newFakeRelease()
	s := releaseOn(t, f)
	s.update(releaseCommittedMsg{committed: f.committed, notices: []string{"a thing to know"}})
	if got := s.status; !strings.Contains(got.text, "a thing to know") || got.kind < statusWarning {
		t.Errorf("the status is %+v, want the notice shown with what was committed", got)
	}
}

func TestConfigClosesABoxWhenTheFilesItWasMadeForChange(t *testing.T) {
	setUpPack(t)
	s := configOn(t, packBackend{})
	s.open(newPicker([]string{"config/orphan.json"}, s.data.owners, s.data.configDir))

	same, err := packBackend{}.load()
	if err != nil {
		t.Fatalf("load() returned error: %v", err)
	}
	s.update(loadedMsg{data: same})
	if !s.modal() {
		t.Fatal("the box was closed by a reload that changed nothing")
	}

	writeFile(t, "config/new.json", "{}")
	if _, err := (packBackend{}).refresh(); err != nil {
		t.Fatalf("refresh() returned error: %v", err)
	}
	changed, err := packBackend{}.load()
	if err != nil {
		t.Fatalf("load() returned error: %v", err)
	}
	s.update(loadedMsg{data: changed})
	if s.modal() {
		t.Error("the box is still open over files that changed")
	}
}

func TestWrapKeepsAWordThatWasBrokenInOneWord(t *testing.T) {
	lines := wrap("aaaa "+strings.Repeat("b", 30), 10, "  ")
	if got := strings.Join(lines, ""); strings.Contains(got, "b b") || strings.Contains(strings.ReplaceAll(got, " ", ""), "bbbb bbb") {
		t.Errorf("the lines are %q, want the long word broken without spaces in it", lines)
	}
	for _, l := range lines[1:] {
		if strings.Contains(strings.TrimLeft(l, " "), " ") {
			t.Errorf("the line %q has a space in a word that was broken", l)
		}
	}
}
