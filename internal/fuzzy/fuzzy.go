// Package fuzzy matches text as fzf does (it uses fzf's algorithm as a library): characters need only be in order, so
// "sdm" finds "Sodium"; every word must match, in any order ("sod ex" finds "Sodium Extra"); and case and accents are
// ignored.
package fuzzy

import (
	"slices"
	"strings"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

func init() {
	// The scheme sets how much a match is worth by where in a string it is: the default one is for words, which is what
	// the names of mods are
	algo.Init("default")
}

// Query is what has been typed to search for: words that a candidate has to match all of.
type Query struct {
	terms [][]rune
}

// Parse reads a query from what was typed, which is words separated by spaces.
func Parse(text string) Query {
	var q Query
	for _, term := range strings.Fields(strings.ToLower(text)) {
		// The matcher normalises the text itself but not the pattern
		q.terms = append(q.terms, algo.NormalizeRunes([]rune(term)))
	}
	return q
}

// Empty is whether there is nothing to search for, which everything matches.
func (q Query) Empty() bool {
	return len(q.terms) == 0
}

// Match is how a candidate matched a query.
type Match struct {
	// Score is how well it matched, which is higher the better. It is only for comparing matches of the same query.
	Score int
	// Positions says which characters were matched, for showing them: Positions[i] is for the i-th of the texts that were
	// matched against, as indexes of its runes, in order and without repeats.
	Positions [][]int
}

// Match matches the query against a candidate with several texts (such as a name and a slug): each word must be found
// in the first text that has it. ok is false if some word is in none; an empty query matches everything.
func (q Query) Match(texts ...string) (m Match, ok bool) {
	m.Positions = make([][]int, len(texts))
	for _, term := range q.terms {
		found := false
		for i, text := range texts {
			if score, positions, ok := matchTerm(term, text); ok {
				m.Score += score
				m.Positions[i] = append(m.Positions[i], positions...)
				found = true
				break
			}
		}
		if !found {
			return Match{}, false
		}
	}
	for i := range m.Positions {
		slices.Sort(m.Positions[i])
		m.Positions[i] = slices.Compact(m.Positions[i])
	}
	return m, true
}

// matchTerm matches one lowercase word against text, returning the score and the matched rune indexes.
func matchTerm(term []rune, text string) (score int, positions []int, ok bool) {
	chars := util.ToChars([]byte(text))
	result, found := algo.FuzzyMatchV2(false, true, true, &chars, term, true, nil)
	if result.Start < 0 {
		return 0, nil, false
	}
	if found != nil {
		positions = slices.Clone(*found)
		slices.Sort(positions)
	}
	return result.Score, positions, true
}
