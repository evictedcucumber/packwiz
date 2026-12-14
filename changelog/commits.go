package changelog

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/evictedcucumber/packwiz/core"
)

// Commit is a commit as the changelog sees it.
type Commit struct {
	// Subject is the first line of the commit message
	Subject string
	// Body is the rest of it, after the blank line that follows the subject
	Body string
}

// ChangesFromCommits reads the commits, oldest first, as conventional commits: what "packwiz commit" writes is read back
// exactly, any other feat, fix or breaking commit is a Note, and the rest is ignored. The changes are squashed to their
// net effect.
func ChangesFromCommits(commits []Commit) []Change {
	var changes []Change
	for _, c := range commits {
		changes = append(changes, changesFromCommit(c)...)
	}
	return squash(changes)
}

// headerRegex is a conventional commit's subject: a type, an optional scope in brackets, an optional "!" for a
// breaking change, then what was done.
var headerRegex = regexp.MustCompile(`^(\w+)(?:\(([^)]*)\))?(!)?: (.+)$`)

func changesFromCommit(c Commit) []Change {
	m := headerRegex.FindStringSubmatch(c.Subject)
	if m == nil {
		return nil
	}
	commitType, scope, breaking, description := strings.ToLower(m[1]), m[2], m[3] == "!", m[4]

	// What packwiz writes says exactly what changed. A commit that lists several changes gives them as bullets in the
	// body.
	var changes []Change
	if bulletScopeFits(scope) {
		for _, line := range bulletLines(c.Body) {
			if change, ok := parseLine(line); ok && scopeFits(change, scope) {
				changes = append(changes, change)
			}
		}
	}
	if len(changes) > 0 {
		return changes
	}
	// Only a subject in the scope packwiz writes it in is read, so that a note that happens to end in "(client)"
	// isn't taken for a mod
	if change, ok := parseLine(description); ok && scopeFits(change, scope) {
		return []Change{change}
	}

	note := Change{
		Kind: Note, Type: commitType, Scope: scope, Text: description,
		Breaking: breaking || hasBreakingFooter(c.Body),
	}
	if note.Bump() == BumpNone {
		return nil
	}
	return []Change{note}
}

// bulletLines are the lines of a commit body that are items in a list.
func bulletLines(body string) []string {
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
			lines = append(lines, item)
		}
	}
	return lines
}

// bulletScopeFits reports whether packwiz writes the bullets of a commit in this scope: the scope of a commit for one
// kind of content, of one for several kinds, of one for files, or of one for both.
func bulletScopeFits(scope string) bool {
	return slices.Contains(ContentFolders, scope) || scope == "mods" || scope == "config" || scope == "pack"
}

// hasBreakingFooter reports whether the last paragraph of the body, where footers are, has a breaking change footer.
func hasBreakingFooter(body string) bool {
	footers := body
	if i := strings.LastIndex(strings.TrimSpace(body), "\n\n"); i >= 0 {
		footers = strings.TrimSpace(body)[i+2:]
	}
	for _, line := range strings.Split(footers, "\n") {
		if strings.HasPrefix(line, "BREAKING CHANGE:") || strings.HasPrefix(line, "BREAKING-CHANGE:") {
			return true
		}
	}
	return false
}

var (
	// modLineRegex is a change to a mod as packwiz commit writes it, e.g. "update Iris 1.7.0 -> 1.7.1 (client)"
	modLineRegex = regexp.MustCompile(`^(add|remove|update) (.+) \((client|server|both)\)$`)
	// fileLineRegex is a change to a file, e.g. "change config/sodium.json" or `add "my file"`.
	fileLineRegex = regexp.MustCompile(`^(add|change|remove) (.+)$`)
	// plainPathRegex is a path written as it is: it has a directory or an extension, which keeps a note like "change
	// render-distance" from being taken for a file. Any other path is quoted.
	plainPathRegex = regexp.MustCompile(`^\S*[/.]\S*$`)
)

// QuoteIfNeeded is s as it is written in a commit message: as it is, unless it is empty, starts with a quote or has
// spaces or characters that aren't printable (such as line breaks), in which case it is a Go string literal, so it can
// be read back exactly and can't continue onto another line.
func QuoteIfNeeded(s string) string {
	if s == "" || s[0] == '"' || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return strconv.Quote(s)
	}
	return s
}

// QuotePath is a file's path as it is written in a commit message: QuoteIfNeeded, and also quoted when it has no
// directory or extension, so that it isn't taken for words.
func QuotePath(path string) string {
	if !plainPathRegex.MatchString(path) {
		return strconv.Quote(path)
	}
	return QuoteIfNeeded(path)
}

// parseLine reads one change in the form packwiz writes it.
func parseLine(line string) (Change, bool) {
	line = strings.TrimSpace(line)
	if m := modLineRegex.FindStringSubmatch(line); m != nil {
		return parseModLine(m[1], m[2], m[3])
	}
	if m := fileLineRegex.FindStringSubmatch(line); m != nil {
		kinds := map[string]Kind{"add": FileAdded, "change": FileChanged, "remove": FileRemoved}
		path := m[2]
		if strings.HasPrefix(path, `"`) {
			unquoted, err := strconv.Unquote(path)
			if err != nil {
				return Change{}, false
			}
			return Change{Kind: kinds[m[1]], Path: unquoted}, true
		}
		if plainPathRegex.MatchString(path) {
			return Change{Kind: kinds[m[1]], Path: path}, true
		}
	}
	return Change{}, false
}

// scopeFits reports whether a commit's scope is one packwiz writes a change like this in: the kind of content for a mod
// (mods, resourcepacks, shaderpacks or datapacks), and config for a file.
func scopeFits(c Change, scope string) bool {
	if scope == "pack" || scope == "mods" && c.IsMod() {
		return true
	}
	if c.IsMod() {
		return slices.Contains(ContentFolders, scope)
	}
	return scope == "config"
}

func parseModLine(verb, rest, sideName string) (Change, bool) {
	side := map[string]string{"client": core.ClientSide, "server": core.ServerSide, "both": core.UniversalSide}[sideName]

	switch verb {
	case "update":
		fromPart, to, ok := splitUpdate(rest)
		if !ok {
			return Change{}, false
		}
		name, from, ok := splitVersion(fromPart)
		if !ok || name == "" {
			return Change{}, false
		}
		return Change{Kind: ModUpdated, Name: name, Side: side, From: from, To: to}, true
	case "add":
		name, version, _ := splitVersion(rest)
		return Change{Kind: ModAdded, Name: name, Side: side, To: version}, true
	default:
		name, version, _ := splitVersion(rest)
		return Change{Kind: ModRemoved, Name: name, Side: side, From: version}, true
	}
}

// splitUpdate splits "Iris 1.7.0 -> 1.7.1" into what comes before the arrow and the version after it, which is quoted if
// it needs to be (see QuoteIfNeeded).
func splitUpdate(s string) (before, to string, ok bool) {
	const arrow = " -> "
	if strings.HasSuffix(s, `"`) {
		for i := 0; i < len(s); i++ {
			if strings.HasPrefix(s[i:], arrow+`"`) {
				if v, err := strconv.Unquote(s[i+len(arrow):]); err == nil {
					return s[:i], v, true
				}
			}
		}
	}
	i := strings.LastIndex(s, arrow)
	if i < 0 || s[i+len(arrow):] == "" {
		return "", "", false
	}
	return s[:i], s[i+len(arrow):], true
}

// splitVersion splits "Iris Shaders 1.8.12" into a name and the version at the end of it. A mod's name can have spaces
// in it, but its version has them only if it is quoted (see QuoteIfNeeded). It reports false if there is no version.
func splitVersion(s string) (name, version string, ok bool) {
	if strings.HasSuffix(s, `"`) {
		for i := 0; i < len(s); i++ {
			if strings.HasPrefix(s[i:], ` "`) {
				if v, err := strconv.Unquote(s[i+1:]); err == nil {
					return s[:i], v, true
				}
			}
		}
	}
	i := strings.LastIndex(s, " ")
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// span is the first and last of the changes made to one mod or file.
type span struct {
	first, last Change
}

// squash reduces changes, oldest first, to what they add up to: one change for each mod or file that ended up
// different, in the order they were first mentioned, and then any notes as they were.
func squash(changes []Change) []Change {
	var order []string
	spans := make(map[string]*span)
	var notes []Change
	for _, c := range changes {
		var key string
		switch {
		case c.Kind == Note:
			notes = append(notes, c)
			continue
		case c.IsMod():
			key = "mod:" + c.Path + "\x00" + c.Name
		default:
			key = "file:" + c.Path
		}
		if s, ok := spans[key]; ok {
			s.last = c
		} else {
			spans[key] = &span{first: c, last: c}
			order = append(order, key)
		}
	}

	var net []Change
	for _, key := range order {
		if c, ok := spans[key].net(); ok {
			net = append(net, c)
		}
	}
	return append(net, notes...)
}

// net is what the changes from first to last add up to, or false if they cancel out.
func (s span) net() (Change, bool) {
	if s.first.IsMod() {
		// Whether it was there before is what the first change to it says, and whether it is there now is what the last does
		existedBefore, existsAfter := s.first.Kind != ModAdded, s.last.Kind != ModRemoved
		switch {
		case !existedBefore && !existsAfter:
			return Change{}, false
		case !existedBefore:
			return Change{Kind: ModAdded, Name: s.last.Name, Side: s.last.Side, To: s.last.To}, true
		case !existsAfter:
			return Change{Kind: ModRemoved, Name: s.last.Name, Side: s.last.Side, From: s.first.From}, true
		case s.first.From == s.last.To:
			return Change{}, false
		default:
			return Change{Kind: ModUpdated, Name: s.last.Name, Side: s.last.Side, From: s.first.From, To: s.last.To}, true
		}
	}

	existedBefore, existsAfter := s.first.Kind != FileAdded, s.last.Kind != FileRemoved
	switch {
	case !existedBefore && !existsAfter:
		return Change{}, false
	case !existedBefore:
		return Change{Kind: FileAdded, Path: s.last.Path}, true
	case !existsAfter:
		return Change{Kind: FileRemoved, Path: s.last.Path}, true
	default:
		return Change{Kind: FileChanged, Path: s.last.Path}, true
	}
}
