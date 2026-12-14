package tui

import (
	"strings"
	"unicode"

	"charm.land/bubbles/v2/key"
	"github.com/charmbracelet/x/ansi"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// Everything on screen is coloured with the roles of package ui (ui.Success, ui.Warning, ui.Muted and so on), never
// with colours of its own, so that how it looks is decided in one place and PACKWIZ_COLOR, NO_COLOR and the config
// file's color apply to the TUI as they do to every command. Colour only adds to what is drawn: with it off the screen
// says the same, which is why what is selected or marked is shown with a symbol as well as a style.

// statusKind is what a status message says, which decides how it is styled.
type statusKind int

const (
	statusNone statusKind = iota
	statusInfo
	statusSuccess
	statusWarning
	statusError
)

// status is a message shown below a screen's content, about what was last done.
type status struct {
	text string
	kind statusKind
}

// render styles the text as one line, however many lines it was written on: an error can be, and the screen counts lines.
func (st status) render() string {
	text := ui.Printable(st.text)
	switch st.kind {
	case statusInfo:
		return ui.Info.Sprint(text)
	case statusSuccess:
		return ui.Success.Sprint(text)
	case statusWarning:
		return ui.Warning.Sprint(text)
	case statusError:
		return ui.Error.Sprint(text)
	}
	return ""
}

func infoStatus(text string) status    { return status{text, statusInfo} }
func successStatus(text string) status { return status{text, statusSuccess} }
func warningStatus(text string) status { return status{text, statusWarning} }
func errorStatus(err error) status     { return status{ui.Printable(err.Error()), statusError} }

// tidy is s made safe to draw as one line, which what comes from outside (a mod's name, a path, an error) may not be: it
// keeps the styling the TUI itself puts on text (SGR sequences) and takes out every other escape sequence and control
// character, which could clear the screen or move the cursor, and the bidi controls, which could make it read as
// something else, and turns a line break or tab into a space. Text that is plain to begin with is returned as it is.
func tidy(s string) string {
	if !strings.ContainsFunc(s, unsafeRune) {
		return s
	}
	var b strings.Builder
	state := byte(0)
	for len(s) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(s, state, nil)
		state = newState
		s = s[n:]
		switch {
		case isSGR(seq):
			b.WriteString(seq)
		case seq == "\n" || seq == "\r" || seq == "\t":
			b.WriteByte(' ')
		case strings.ContainsFunc(seq, unsafeRune):
		default:
			b.WriteString(seq)
		}
	}
	return b.String()
}

func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

// isSGR is whether seq only sets the style of text, as "\x1b[1;31m" does. A private CSI that also ends in "m", such as
// "\x1b[>4;2m", changes how the terminal behaves instead.
func isSGR(seq string) bool {
	params, ok := strings.CutPrefix(seq, "\x1b[")
	if !ok {
		return false
	}
	params, ok = strings.CutSuffix(params, "m")
	return ok && !strings.ContainsFunc(params, func(r rune) bool { return !strings.ContainsRune("0123456789;:", r) })
}

// clip cuts s to width columns, ending it with an ellipsis if anything was cut off. It measures what is shown, so s can
// be styled: what is left of it keeps its style. It is what every line drawn goes through, so it is where text that came
// from outside is made safe to draw (see tidy).
func clip(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(tidy(s), width, "…")
}

// tail is the end of s if all of it is wider than width, with an ellipsis where it was cut, so that the end of text being
// typed, and the cursor after it, stay in sight.
func tail(s string, width int) string {
	if w := ansi.StringWidth(s); w > width && width > 0 {
		return "…" + ansi.TruncateLeft(s, w-width+1, "")
	}
	return s
}

// padRight adds spaces to s until it is width columns wide, leaving it as it is if it is already.
func padRight(s string, width int) string {
	if w := ansi.StringWidth(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// spread puts left at the start of a line width columns wide and right at its end, if there is room for both with a
// gap between: otherwise it is just left, cut off if that doesn't fit.
func spread(left, right string, width int) string {
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 2 {
		return clip(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// hints shows key bindings as "key description" pairs, as many as fit in width columns; the rest are dropped.
func hints(bindings []key.Binding, width int) string {
	var b strings.Builder
	used := 0
	for _, binding := range bindings {
		if !binding.Enabled() {
			continue
		}
		help := binding.Help()
		hint := ui.Bold.Sprint(help.Key) + " " + ui.Muted.Sprint(help.Desc)
		w := ansi.StringWidth(help.Key) + 1 + ansi.StringWidth(help.Desc)
		if used > 0 {
			w += 2
		}
		if used+w > width {
			break
		}
		if used > 0 {
			b.WriteString("  ")
		}
		b.WriteString(hint)
		used += w
	}
	return b.String()
}

// frame draws a rounded border around lines, each of which is cut off or padded to width columns first, so the box is
// width+4 columns wide: the border, a space of padding, and what is inside.
func frame(lines []string, width int) []string {
	width = max(width, 1)
	out := make([]string, 0, len(lines)+2)
	out = append(out, ui.Muted.Sprint("╭"+strings.Repeat("─", width+2)+"╮"))
	side := ui.Muted.Sprint("│")
	for _, line := range lines {
		out = append(out, side+" "+padRight(clip(line, width), width)+" "+side)
	}
	out = append(out, ui.Muted.Sprint("╰"+strings.Repeat("─", width+2)+"╯"))
	return out
}

// centre puts box, which is no wider than width, in the middle of an area width columns wide and height lines high,
// and returns its lines: exactly height of them, if the box is no higher.
func centre(box []string, width, height int) []string {
	top := max((height-len(box))/2, 0)
	out := make([]string, 0, height)
	for range top {
		out = append(out, "")
	}
	for _, line := range box {
		out = append(out, strings.Repeat(" ", max((width-ansi.StringWidth(line))/2, 0))+line)
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out[:height]
}

// highlight shows the characters of text that are at positions (indexes of its runes) in style. Runs of them are styled
// together, so a match is one style rather than one for each letter of it.
func highlight(text string, positions []int, style ui.Style) string {
	if len(positions) == 0 {
		return text
	}
	matched := make(map[int]bool, len(positions))
	for _, p := range positions {
		matched[p] = true
	}
	runes := []rune(text)
	var b strings.Builder
	for i := 0; i < len(runes); {
		j := i
		for j < len(runes) && matched[j] == matched[i] {
			j++
		}
		if segment := string(runes[i:j]); matched[i] {
			b.WriteString(style.Sprint(segment))
		} else {
			b.WriteString(segment)
		}
		i = j
	}
	return b.String()
}

// wrap breaks text into lines no wider than width, at spaces where it can, and gives every line after the first indent (a
// hanging indent, so that what is wrapped reads as one thing). Styling is kept, and isn't counted.
func wrap(text string, width int, indent string) []string {
	if width <= 0 {
		return nil
	}
	// Each line of text that has more than one is wrapped on its own
	if strings.Contains(text, "\n") {
		var out []string
		for _, line := range strings.Split(text, "\n") {
			out = append(out, wrap(line, width, indent)...)
		}
		return out
	}
	indentWidth := ansi.StringWidth(indent)
	if ansi.StringWidth(text) <= width || width <= indentWidth+1 {
		return []string{text}
	}
	// The first line may use the full width and the others have width less their indent, so wrap
	// to that and indent what follows
	first, rest := splitFirst(text, ansi.Wrap(text, width, ""))
	if rest == "" {
		return []string{first}
	}
	out := []string{first}
	for _, line := range strings.Split(ansi.Wrap(rest, width-indentWidth, ""), "\n") {
		out = append(out, indent+line)
	}
	return out
}

// splitFirst cuts the first line of wrapped (text with line breaks put in) off text and returns it and what is after it,
// which is taken from text itself so that a word that was broken in two isn't rejoined with a space. Styled text, whose
// wrapped form isn't a prefix of it, has its line breaks turned into spaces instead.
func splitFirst(text, wrapped string) (first, rest string) {
	first, after, _ := strings.Cut(wrapped, "\n")
	if after != "" && strings.HasPrefix(text, first) {
		return first, strings.TrimLeft(text[len(first):], " \n")
	}
	return first, strings.ReplaceAll(after, "\n", " ")
}
