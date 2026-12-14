package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// modRefHelp says how a mod is given to the commands that take one, for their help.
const modRefHelp = `The mod is given by its slug (the name of its .pw.toml file without the extension), that file name, or a path to it. If
that is no mod's, what was given is searched for in the names and slugs of the mods, fuzzily as fzf does, so a part of a
name is enough ("sdm" is Sodium, and "sod ex" is Sodium Extra): if exactly one mod matches it is used, and you are told
which, and if several do none is, and they are listed. A path that isn't there is never searched for.`

// maxCandidates is how many mods an error lists when what was typed matches several, before saying how many more
const maxCandidates = 5

// resolveMod finds the mod a command was given: an exact slug, .pw.toml file name or path (Index.FindMods) is always
// that mod (an error listing them, if a slug is several mods'), else the reference is searched for fuzzily. Exactly one match is returned as matched, for the caller to say
// which was meant; several is an error listing them. A reference with a folder in it is a path and is never searched
// for.
func resolveMod(index core.Index, ref string) (path string, matched *core.ModMatch, err error) {
	switch paths := index.FindMods(ref); len(paths) {
	case 0:
	case 1:
		return paths[0], nil, nil
	default:
		// The same slug in two folders (mods/x.pw.toml and resourcepacks/x.pw.toml) is no more one mod than the other
		for i, p := range paths {
			if rel, err := index.RelIndexPath(p); err == nil {
				paths[i] = rel
			}
		}
		return "", nil, fmt.Errorf("%q is the slug of several mods, and it isn't clear which is meant: %s; specify a path to its .pw.toml file", ref, strings.Join(paths, ", "))
	}
	notFound := fmt.Errorf("Can't find %q; please ensure you have run packwiz refresh and specify its slug, its .pw.toml file name, or a path to that file", ref)
	if strings.TrimSpace(ref) == "" || strings.ContainsAny(ref, `/\`) {
		return "", nil, notFound
	}

	// Its file name with its extension is also what someone might shorten
	matches, err := index.SearchMods(strings.TrimSuffix(strings.TrimSuffix(ref, core.MetaExtension), core.MetaExtensionOld))
	if err != nil {
		return "", nil, err
	}
	switch len(matches) {
	case 0:
		return "", nil, notFound
	case 1:
		return matches[0].Path, &matches[0], nil
	}

	candidates := make([]string, 0, maxCandidates+1)
	for i, m := range matches {
		if i == maxCandidates {
			candidates = append(candidates, fmt.Sprintf("and %d more", len(matches)-maxCandidates))
			break
		}
		candidates = append(candidates, fmt.Sprintf("%s (%s)", m.Name, m.Slug))
	}
	return "", nil, fmt.Errorf("%q matches several mods, and it isn't clear which is meant: %s; specify its slug, its .pw.toml file name, or a path to that file", ref, strings.Join(candidates, ", "))
}

// findMod is resolveMod for a command that goes on with the mod it finds: it says which mod a part of a name was taken
// for, and if there is none ends the command with the reason.
func findMod(index core.Index, ref string) string {
	path, matched, err := resolveMod(index, ref)
	if err != nil {
		ui.Error.For(os.Stderr).Println(err)
		os.Exit(1)
	}
	if matched != nil {
		ui.Info.Printf("%s isn't the name of a mod, so using %s (%s), which it matches\n", ui.Bold.Sprint(ref), ui.Bold.Sprint(matched.Name), matched.Slug)
	}
	return path
}
