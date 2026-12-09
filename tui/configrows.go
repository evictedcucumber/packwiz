package tui

import (
	"slices"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/fuzzy"
)

// stateFilter is which config files the config screen shows, by their state, as "packwiz config list --state" does.
type stateFilter int

const (
	allStates stateFilter = iota
	validState
	invalidState
	missingState
)

func (f stateFilter) String() string {
	switch f {
	case validState:
		return "valid"
	case invalidState:
		return "invalid"
	case missingState:
		return "missing"
	}
	return "all"
}

func (f stateFilter) next() stateFilter {
	return (f + 1) % 4
}

func (f stateFilter) showsValid() bool   { return f == allStates || f == validState }
func (f stateFilter) showsInvalid() bool { return f == allStates || f == invalidState }
func (f stateFilter) showsMissing() bool { return f == allStates || f == missingState }

type rowKind int

const (
	// groupRow is the heading of a mod, or of the files nothing claims
	groupRow rowKind = iota
	fileRow
	// missingRow is an entry of a mod's config-files that matches no tracked file
	missingRow
)

// invalidGroup is the id of the group of files that nothing claims. The id of any other group is the key of its owner (see
// owner.key), which is never this.
const invalidGroup = "(invalid)"

// row is a line of the config screen's tree.
type row struct {
	kind  rowKind
	group string
	// owner is who claims the row's file, or the group is for: of kind ownerNone in the group of files nothing claims
	owner owner
	// path is the file of a fileRow, or the config-files entry of a missingRow
	path string

	// While searching: score and the matched rune indexes (of path, or title for a group)
	score     int
	positions []int

	// The rest is for a groupRow
	title string
	// files are the files in the group that the state filter shows, whether or not the group is folded
	files  []string
	count  int
	folded bool

	last bool
}

type rowKey struct {
	kind  rowKind
	group string
	path  string
}

func (r row) key() rowKey {
	return rowKey{r.kind, r.group, r.path}
}

// buildRows makes the rows of the tree that "packwiz config list" prints, keeping only what filter and search match.
// Folded groups hide their rows but keep their files. Nothing is folded while searching, so a match isn't hidden.
// Each word of the search must be in a row's path or in the name of its group, so "sodium json" finds Sodium's json files.
func buildRows(tree core.ConfigFileTree, filter stateFilter, folded map[string]bool, search fuzzy.Query) []row {
	var rows []row
	searching := !search.Empty()
	add := func(o owner, files, missing []string) {
		var children []row
		if filter.showsValid() {
			for _, f := range files {
				children = append(children, row{kind: fileRow, group: o.key(), owner: o, path: f})
			}
		}
		if filter.showsMissing() {
			for _, e := range missing {
				children = append(children, row{kind: missingRow, group: o.key(), owner: o, path: e})
			}
		}
		children, titlePositions := searchRows(children, o.name, search)
		heading := row{kind: groupRow, group: o.key(), owner: o, title: o.name, positions: titlePositions}
		rows = appendGroup(rows, heading, children, folded[o.key()] && !searching)
	}
	for _, o := range tree.Owners {
		kind := ownerLoader
		if o.Owner == core.ConfigOwnerPack {
			kind = ownerPack
		}
		add(owner{kind: kind, id: o.Owner, name: o.Name, slug: o.Owner, entries: o.Entries}, o.Files, o.Missing)
	}
	for _, m := range tree.Mods {
		add(modOwner(m.Mod), m.Files, m.Missing)
	}
	if filter.showsInvalid() {
		var children []row
		for _, f := range tree.Unclaimed {
			children = append(children, row{kind: fileRow, group: invalidGroup, path: f})
		}
		children, titlePositions := searchRows(children, "Invalid", search)
		heading := row{kind: groupRow, group: invalidGroup, title: "Invalid", positions: titlePositions}
		rows = appendGroup(rows, heading, children, folded[invalidGroup] && !searching)
	}
	return rows
}

// searchRows keeps the rows of a group, called title, that search matches: each word of it has to be in the row's path or
// in the title, the path first. It gives each a score and the characters of its path that matched, and says which
// characters of the title were found, for the group's own row. Everything matches nothing being searched for.
func searchRows(children []row, title string, search fuzzy.Query) (matched []row, titlePositions []int) {
	if search.Empty() {
		return children, nil
	}
	for _, c := range children {
		m, ok := search.Match(c.path, title)
		if !ok {
			continue
		}
		c.score, c.positions = m.Score, m.Positions[0]
		titlePositions = append(titlePositions, m.Positions[1]...)
		matched = append(matched, c)
	}
	slices.Sort(titlePositions)
	return matched, slices.Compact(titlePositions)
}

func appendGroup(rows []row, heading row, children []row, folded bool) []row {
	if len(children) == 0 {
		return rows
	}
	for _, c := range children {
		if c.kind == fileRow {
			heading.files = append(heading.files, c.path)
		}
	}
	heading.count = len(children)
	heading.folded = folded
	rows = append(rows, heading)
	if folded {
		return rows
	}
	children[len(children)-1].last = true
	return append(rows, children...)
}

type stateCounts struct {
	valid, invalid, missing int
}

func countStates(tree core.ConfigFileTree) stateCounts {
	counts := stateCounts{invalid: len(tree.Unclaimed)}
	for _, o := range tree.Owners {
		counts.valid += len(o.Files)
		counts.missing += len(o.Missing)
	}
	for _, m := range tree.Mods {
		counts.valid += len(m.Files)
		counts.missing += len(m.Missing)
	}
	return counts
}
