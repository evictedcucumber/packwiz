package core

import (
	"maps"
	"slices"
	"strings"
)

// ModConfigFiles is a mod and the config files it claims (see Mod.ConfigFiles).
type ModConfigFiles struct {
	Mod *Mod
	// Files are the paths, relative to the pack and sorted, that Mod's ConfigFiles claims and the index tracks.
	Files []string
	// Missing are the entries of Mod's ConfigFiles, sorted and as written in its metadata file, that no tracked file
	// matches. It is what has to be taken out of ConfigFiles to remove the claim.
	Missing []string
}

// OwnerConfigFiles is ModConfigFiles for the pack as a whole or a mod loader (see Pack.ConfigFiles).
type OwnerConfigFiles struct {
	// Owner is who it is, as it is in Pack.ConfigFiles: ConfigOwnerPack, or the name of a mod loader.
	Owner string
	// Name is Owner as it is written for people (see Pack.ConfigOwnerName).
	Name string
	// Entries are all of the owner's entries in Pack.ConfigFiles.
	Entries []string
	// Files are the paths, relative to the pack and sorted, that the owner claims and the index tracks.
	Files []string
	// Missing are the owner's entries, sorted, that no tracked file matches.
	Missing []string
}

// ConfigFileTree groups the pack's tracked files that aren't a mod's own metadata or destination file - normally what
// is in its config/ folder - by who claims each one.
type ConfigFileTree struct {
	// Owners are the pack as a whole and the mod loaders that claim at least one tracked file, or have an entry that
	// matches none: the pack first, then the loaders in alphabetical order. A file that an owner and a mod both claim
	// is listed under each of them.
	Owners []OwnerConfigFiles
	// Mods are the mods that claim at least one tracked file, or have an entry in their ConfigFiles that matches none,
	// in alphabetical order of their name. A file that more than one mod's ConfigFiles claims is listed under each of
	// them.
	Mods []ModConfigFiles
	// Unclaimed are the tracked files (sorted) that nothing claims: e.g. left behind by a mod that has since been
	// removed, or never linked to the mod that installed it.
	Unclaimed []string
}

// claimsPath reports whether an entry from a mod's ConfigFiles accounts for a path relative to the pack. An entry
// ending in "/" claims everything under that folder; any other entry claims only that exact path.
func claimsPath(entry, p string) bool {
	if entry == "" {
		return false
	}
	if strings.HasSuffix(entry, "/") {
		return strings.HasPrefix(p, entry)
	}
	return entry == p
}

// ConfigEntry turns a path relative to the pack into an entry for a mod's ConfigFiles: a folder (isDir) gets a
// trailing "/" and the pack's config folder (configDir, from ConfigDirOfMods, or "") is taken out. It is "" for the
// config folder itself, which no entry can be written for.
func ConfigEntry(rel string, isDir bool, configDir string) string {
	if isDir && !strings.HasSuffix(rel, "/") {
		rel += "/"
	}
	if configDir != "" {
		rel = strings.TrimPrefix(rel, configDir+"/")
	}
	return rel
}

// EntryClaims reports whether entry, an entry of a mod's ConfigFiles written as it is in the mod's metadata file,
// claims path, a path relative to the pack as the index has it. configDir is the pack's config folder, as for
// ConfigEntry.
func EntryClaims(entry, configDir, path string) bool {
	if entry != "" && configDir != "" {
		entry = configDir + "/" + entry
	}
	return claimsPath(entry, path)
}

// ClaimingEntries returns the entries, each once, that claim path: what has to be taken out for their owner to stop
// claiming it. configDir is the pack's config folder, as for ConfigEntry.
func ClaimingEntries(entries []string, configDir, path string) []string {
	var claiming []string
	for _, entry := range entries {
		if EntryClaims(entry, configDir, path) && !slices.Contains(claiming, entry) {
			claiming = append(claiming, entry)
		}
	}
	return claiming
}

// resolveClaims finds what entries, written as if the pack kept its files at the root of the game directory, claim of
// the tracked paths: the paths they claim, which are marked in claimed, and the entries that claim none, sorted and
// without repeats. prefix is the pack's config folder and a "/" (or nothing), which the entries are resolved against.
func resolveClaims(entries []string, prefix string, paths []string, claimed map[string]bool) (files, missing []string) {
	claims := make([]string, len(entries))
	for i, entry := range entries {
		// An empty entry claims nothing, not the whole of the config folder
		if entry != "" {
			claims[i] = prefix + entry
		}
	}
	for _, p := range paths {
		if slices.ContainsFunc(claims, func(claim string) bool { return claimsPath(claim, p) }) {
			claimed[p] = true
			files = append(files, p)
		}
	}
	for i, claim := range claims {
		if !slices.ContainsFunc(paths, func(p string) bool { return claimsPath(claim, p) }) {
			missing = append(missing, entries[i])
		}
	}
	slices.Sort(missing)
	return files, slices.Compact(missing)
}

// ConfigFileTree groups the tracked config-like files by who claims each (the pack, its loaders, the mods).
//
// Entries are written as if the pack kept its files at the game directory's root. With a mod that has a
// ConfigDirResolver (e.g. Configured Defaults) they are resolved against its folder: "config/sodium.json" claims
// "configureddefaults/config/sodium.json". An entry matching no tracked file is in its owner's Missing; it goes by the
// index, so a file just deleted from disk is still tracked until refresh.
func (in Index) ConfigFileTree(mods []*Mod, pack Pack) (ConfigFileTree, error) {
	sorted := slices.Clone(mods)
	slices.SortFunc(sorted, func(a, b *Mod) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	prefix := ""
	if dir := ConfigDirOfMods(mods); dir != "" {
		prefix = dir + "/"
	}

	dests := make(map[string]bool, len(mods))
	for _, mod := range mods {
		if mod.FileName == "" {
			continue
		}
		dest, err := in.RelIndexPath(mod.GetDestFilePath())
		if err != nil {
			return ConfigFileTree{}, err
		}
		dests[dest] = true
	}

	var paths []string
	for p, file := range in.Files {
		if file.IsMetaFile() || dests[p] {
			continue
		}
		paths = append(paths, p)
	}
	slices.Sort(paths)

	claimed := make(map[string]bool, len(paths))
	var tree ConfigFileTree

	// The pack comes first, then the rest, which is whichever loaders have entries, in order: an owner that the pack
	// doesn't have (see Pack.IsConfigOwner) is here too, so that what it claims isn't shown as if nothing did
	owners := slices.Sorted(maps.Keys(pack.ConfigFiles))
	if i := slices.Index(owners, ConfigOwnerPack); i > 0 {
		owners = slices.Insert(slices.Delete(owners, i, i+1), 0, ConfigOwnerPack)
	}
	for _, owner := range owners {
		entries := pack.ConfigFiles[owner]
		files, missing := resolveClaims(entries, prefix, paths, claimed)
		if len(files) > 0 || len(missing) > 0 {
			tree.Owners = append(tree.Owners, OwnerConfigFiles{
				Owner: owner, Name: pack.ConfigOwnerName(owner), Entries: slices.Clone(entries), Files: files, Missing: missing,
			})
		}
	}

	for _, mod := range sorted {
		files, missing := resolveClaims(mod.ConfigEntries(), prefix, paths, claimed)
		if len(files) > 0 || len(missing) > 0 {
			tree.Mods = append(tree.Mods, ModConfigFiles{Mod: mod, Files: files, Missing: missing})
		}
	}

	for _, p := range paths {
		if !claimed[p] {
			tree.Unclaimed = append(tree.Unclaimed, p)
		}
	}
	return tree, nil
}

// claimEntry adds path to entries, and reports whether it did: false if it was there, or is empty, which would claim
// everything in the config folder.
func claimEntry(entries []string, path string) ([]string, bool) {
	if path == "" || slices.Contains(entries, path) {
		return entries, false
	}
	return append(entries, path), true
}

// unclaimEntry takes path out of entries, however many times it is there, and reports whether it was there.
func unclaimEntry(entries []string, path string) ([]string, bool) {
	if !slices.Contains(entries, path) {
		return entries, false
	}
	return slices.DeleteFunc(entries, func(entry string) bool { return entry == path }), true
}
