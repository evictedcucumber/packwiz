package modrinth

import (
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/evictedcucumber/packwiz/changelog"
	"github.com/evictedcucumber/packwiz/cmd"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	modrinthApi "github.com/evictedcucumber/packwiz/modrinth/api"
	"github.com/spf13/cobra"
)

var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Check that the mods are valid, have their dependencies, and are on the sides they need to be",
	Long: `Check the pack, without changing it, for what would go wrong once it is exported or played:

  - every mod's metadata file can be read and has what it needs: a file name, a download and its hash, and the Modrinth
    project and version it came from (a missing name, side or recorded version only warns)
  - a mod's download is over https from a host Modrinth allows in a pack (see 'packwiz modrinth export --help'), or it warns
  - a sha1, sha256 or sha512 hash is hexadecimal and the right length for its format
  - no two mods are the same Modrinth project, or install to the same file (ignoring case)
  - every required dependency is in the pack, and nothing in it is incompatible with something else
  - every mod that a mod on the client requires is on the client too (see 'packwiz modrinth add')
  - pack.toml has a Minecraft version, a NeoForge version and a version for the pack
  - every tracked config file is claimed by a mod's config-files, or by the pack's or its loader's in pack.toml (see
    'packwiz config list --state invalid'), and every entry in any of them matches a file in the pack (see 'packwiz
    config list --state missing')

What a mod depends on is what its metadata records. For a mod that records nothing it is looked up on Modrinth, which
needs the network; if that fails, those mods' dependencies aren't checked, and it says so.

The command fails if it finds errors. Warnings are about things that don't stop the pack from working, and don't.

'packwiz fix' fixes what can be fixed of what this finds.`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		pack, err := core.LoadPack()
		if err != nil {
			ui.Error.Println(err)
			os.Exit(1)
		}
		index, err := pack.LoadIndex()
		if err != nil {
			ui.Error.Println(err)
			os.Exit(1)
		}

		ui.Muted.Println("Checking the pack...")
		v := validatePack(pack, index)
		v.print()
		if v.errors() > 0 {
			os.Exit(1)
		}
	},
}

type severity int

const (
	severityWarning severity = iota
	severityError
)

type problem struct {
	severity severity
	message  string
}

type subject struct {
	name     string
	path     string
	problems []problem
}

type entry struct {
	path string
	name string
	mod  *core.Mod
}

var packEntry = entry{name: "The pack"}

type dependencyNeed struct {
	by entry
	id string
}

// validation is what was found wrong with a pack. Nothing is saved: the mods it reads are only changed in memory, to
// have what Modrinth says they depend on.
type validation struct {
	// mods is how many metadata files the pack has, however many of them could be read
	mods int
	// subjects are the metadata files, and the pack under "", that have anything wrong with them, by path
	subjects map[string]*subject
	// entries are the metadata files that could be read; missing is what they require that the pack lacks, for fixing.
	entries []entry
	missing []dependencyNeed
	// missingConfigFiles are the entries of a mod's config-files that match no file in the pack, by mod, for fixing it
	missingConfigFiles []missingConfig
	// missingOwnerConfigFiles are the same for the pack and its mod loader, whose config-files are in pack.toml
	missingOwnerConfigFiles []missingOwnerConfig
}

// missingOwnerConfig is the entries of the pack's or its loader's config-files in pack.toml, as written there, that match
// no file in the pack
type missingOwnerConfig struct {
	// owner is who they are for, as it is in pack.toml's config-files, and name is that as it is written for people
	owner, name string
	entries     []string
}

// missingConfig is the entries of a mod's config-files, as written in its metadata file, that match no file in the pack
type missingConfig struct {
	by      entry
	entries []string
}

func validatePack(pack core.Pack, index core.Index) *validation {
	v := &validation{subjects: make(map[string]*subject)}
	v.checkPack(pack)

	entries := v.readMods(index)
	v.entries = entries
	for _, e := range entries {
		v.checkMod(e)
	}
	v.checkDuplicates(entries)
	v.checkDependencies(pack, entries)
	v.checkConfigFiles(pack, index, entries)
	return v
}

func (v *validation) add(e entry, sev severity, format string, args ...any) {
	s := v.subjects[e.path]
	if s == nil {
		s = &subject{name: e.name, path: e.path}
		v.subjects[e.path] = s
	}
	s.problems = append(s.problems, problem{severity: sev, message: fmt.Sprintf(format, args...)})
}

func (v *validation) errorf(e entry, format string, args ...any) {
	v.add(e, severityError, format, args...)
}

func (v *validation) warnf(e entry, format string, args ...any) {
	v.add(e, severityWarning, format, args...)
}

func (v *validation) count(sev severity) int {
	n := 0
	for _, s := range v.subjects {
		for _, p := range s.problems {
			if p.severity == sev {
				n++
			}
		}
	}
	return n
}

func (v *validation) errors() int   { return v.count(severityError) }
func (v *validation) warnings() int { return v.count(severityWarning) }

func (v *validation) checkPack(pack core.Pack) {
	if _, err := pack.GetMCVersion(); err != nil {
		v.errorf(packEntry, "has no Minecraft version (versions.minecraft in pack.toml)")
	}
	if len(pack.GetLoaders()) == 0 {
		v.errorf(packEntry, "has no NeoForge version (versions.neoforge in pack.toml), so an exported pack has no mod loader")
	}
	if pack.Version == "" {
		v.warnf(packEntry, "has no version (version in pack.toml), which a Modrinth pack needs")
	}
}

// readMods reads the metadata files the index lists, in the order of their paths, reporting the ones that can't be read
func (v *validation) readMods(index core.Index) []entry {
	var entries []entry
	for _, path := range slices.Sorted(maps.Keys(index.Files)) {
		if !index.Files[path].IsMetaFile() {
			continue
		}
		v.mods++
		mod, err := core.LoadMod(index.ResolveIndexPath(path))
		if err != nil {
			v.errorf(entry{path: path, name: path}, "can't be read: %v", err)
			continue
		}
		name := mod.Name
		if name == "" {
			name = path
		}
		entries = append(entries, entry{path: path, name: name, mod: &mod})
	}
	return entries
}

// hexHashLengths is how many hexadecimal characters a hash of each format has.
var hexHashLengths = map[string]int{"sha1": 40, "sha256": 64, "sha512": 128}

func isHex(s string, length int) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == length
}

func (v *validation) checkMod(e entry) {
	mod := e.mod

	if mod.Name == "" {
		v.warnf(e, "has no name")
	}
	if mod.FileName == "" {
		v.errorf(e, "has no file name")
	}

	switch mod.Download.Mode {
	case "", core.ModeURL:
		if mod.Download.URL == "" {
			v.errorf(e, "has no download URL")
		} else if u, err := url.Parse(mod.Download.URL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			v.errorf(e, "download URL %q isn't a web address", mod.Download.URL)
		} else if !slices.Contains(whitelistedHosts, strings.ToLower(u.Hostname())) {
			v.warnf(e, "downloads from %q, which isn't one of %s", u.Hostname(), strings.Join(whitelistedHosts, ", "))
		} else if u.Scheme != "https" {
			v.warnf(e, "downloads over http, not https")
		}
	default:
		v.errorf(e, "download mode %q isn't supported, only %q is", mod.Download.Mode, core.ModeURL)
	}
	if mod.Download.HashFormat == "" {
		v.errorf(e, "has no hash format")
	} else if _, err := core.GetHashImpl(mod.Download.HashFormat); err != nil {
		v.errorf(e, "hash format %q isn't known", mod.Download.HashFormat)
	}
	if mod.Download.Hash == "" {
		v.errorf(e, "has no hash")
	} else if size, ok := hexHashLengths[mod.Download.HashFormat]; ok && !isHex(mod.Download.Hash, size) {
		v.errorf(e, "hash isn't %d hexadecimal characters, as %s is", size, mod.Download.HashFormat)
	}

	switch mod.Side {
	case core.ClientSide, core.ServerSide, core.UniversalSide:
	case core.EmptySide:
		v.warnf(e, "has no side, so it is on both")
	default:
		v.errorf(e, "side %q isn't one of %s, %s or %s", mod.Side, core.ClientSide, core.ServerSide, core.UniversalSide)
	}

	if data, ok := modrinthUpdateData(mod); !ok {
		v.warnf(e, "isn't from Modrinth, so it can't be updated and its dependencies can't be checked")
	} else {
		if data.ProjectID == "" {
			v.errorf(e, "has no Modrinth project ID (mod-id)")
		}
		if data.InstalledVersion == "" {
			v.errorf(e, "has no Modrinth version ID (version)")
		}
	}

	if mod.Version == "" {
		v.warnf(e, "doesn't record its version; 'packwiz fix' and 'packwiz commit' save it")
	}
}

func (v *validation) checkDuplicates(entries []entry) {
	projects := make(map[string]entry)
	files := make(map[string]entry)
	for _, e := range entries {
		if data, ok := modrinthUpdateData(e.mod); ok && data.ProjectID != "" {
			if first, exists := projects[data.ProjectID]; exists {
				v.errorf(e, "is the same Modrinth project as %s", first.path)
			} else {
				projects[data.ProjectID] = e
			}
		}
		if e.mod.FileName == "" {
			continue
		}
		// Case-insensitive, as a file system may be
		dest := strings.ToLower(e.mod.GetDestFilePath())
		if first, exists := files[dest]; exists {
			v.errorf(e, "installs to the same file as %s", first.path)
		} else {
			files[dest] = e
		}
	}
}

func (v *validation) checkDependencies(pack core.Pack, entries []entry) {
	var managed []entry
	for _, e := range entries {
		if ProjectID(e.mod) != "" {
			managed = append(managed, e)
		}
	}
	installed := installedProjects(pack, entries)

	v.lookUpDependencies(managed)

	var missing []dependencyNeed
	var missingIDs []string
	for _, e := range managed {
		for _, dep := range e.mod.Dependencies {
			name, present := installed[dep.ID]
			switch {
			case dep.Type == "required" && !present:
				missing = append(missing, dependencyNeed{by: e, id: dep.ID})
				missingIDs = append(missingIDs, dep.ID)
			case dep.Type == "incompatible" && present:
				v.errorf(e, "is incompatible with %q, which is in the pack", name)
			}
		}
	}
	v.missing = missing
	names := projectNames(missingIDs)
	for _, m := range missing {
		v.errorf(m.by, "requires %q, which isn't in the pack", names[m.id])
	}

	mods := make([]*core.Mod, len(managed))
	byMod := make(map[*core.Mod]entry, len(managed))
	for i, e := range managed {
		mods[i] = e.mod
		byMod[e.mod] = e
	}
	for _, p := range sidePromotions(mods) {
		v.errorf(byMod[p.mod], "is only on the server, but %q needs it on the client; its side should be %q", p.neededBy.Name, core.UniversalSide)
	}
}

// checkConfigFiles reports tracked files that no mod, the pack or its loader claims, config-files entries that match no
// file, and owners in pack.toml that are neither the pack nor a loader.
func (v *validation) checkConfigFiles(pack core.Pack, index core.Index, entries []entry) {
	mods := make([]*core.Mod, len(entries))
	byMod := make(map[*core.Mod]entry, len(entries))
	for i, e := range entries {
		mods[i] = e.mod
		byMod[e.mod] = e
	}
	tree, err := index.ConfigFileTree(mods, pack)
	if err != nil {
		v.warnf(packEntry, "config files couldn't be checked: %v", err)
		return
	}

	for _, owner := range slices.Sorted(maps.Keys(pack.ConfigFiles)) {
		if !pack.IsConfigOwner(owner) {
			v.warnf(packEntry, "pack.toml's config-files has %q, which is neither the pack nor a mod loader that it has", owner)
		}
	}

	for _, o := range tree.Owners {
		if len(o.Missing) == 0 {
			continue
		}
		who := o.Name
		if o.Owner == core.ConfigOwnerPack {
			who = "the pack"
		}
		noun, verb := "entries", "match"
		if len(o.Missing) == 1 {
			noun, verb = "entry", "matches"
		}
		v.warnf(packEntry, "pack.toml's config-files for %s has %d %s that %s no file in the pack: %s", who, len(o.Missing), noun, verb, listNames(o.Missing, 5))
		v.missingOwnerConfigFiles = append(v.missingOwnerConfigFiles, missingOwnerConfig{owner: o.Owner, name: o.Name, entries: o.Missing})
	}

	for _, m := range tree.Mods {
		if len(m.Missing) == 0 {
			continue
		}
		e := byMod[m.Mod]
		noun, verb := "entries", "match"
		if len(m.Missing) == 1 {
			noun, verb = "entry", "matches"
		}
		v.warnf(e, "config-files has %d %s that %s no file in the pack: %s", len(m.Missing), noun, verb, listNames(m.Missing, 5))
		v.missingConfigFiles = append(v.missingConfigFiles, missingConfig{by: e, entries: m.Missing})
	}

	if len(tree.Unclaimed) == 0 {
		return
	}
	noun, verb := "files", "aren't"
	if len(tree.Unclaimed) == 1 {
		noun, verb = "file", "isn't"
	}
	v.errorf(packEntry, "%d %s %s claimed by any mod, the mod loader or the pack: %s", len(tree.Unclaimed), noun, verb, listNames(tree.Unclaimed, 5))
}

// installedProjects is the projects the pack has, by ID, with the name of the mod that is each. Forgified Fabric API
// takes the place of Fabric API, so a pack that runs Fabric mods has that too.
func installedProjects(pack core.Pack, entries []entry) map[string]string {
	installed := make(map[string]string)
	for _, e := range entries {
		if id := ProjectID(e.mod); id != "" {
			installed[id] = e.name
		}
	}
	if runsFabricMods(pack, slices.Collect(maps.Keys(installed))) {
		installed[fabricAPIProjectID] = installed[forgifiedFabricAPIProjectID]
	}
	return installed
}

// lookUpDependencies gives the mods that record no dependencies what Modrinth says their installed version depends on,
// as a mod that depends on nothing can't be told from one that was added before dependencies were recorded. Those that
// can't be looked up are reported together, as there is usually one reason for all of them.
func (v *validation) lookUpDependencies(entries []entry) {
	var unrecorded []entry
	var versionIDs []string
	for _, e := range entries {
		if data, _ := modrinthUpdateData(e.mod); len(e.mod.Dependencies) == 0 && data.InstalledVersion != "" {
			unrecorded = append(unrecorded, e)
			versionIDs = append(versionIDs, data.InstalledVersion)
		}
	}
	if len(unrecorded) == 0 {
		return
	}
	slices.Sort(versionIDs)
	versionIDs = slices.Compact(versionIDs)

	versions := make(map[string]*modrinthApi.Version, len(versionIDs))
	var lookupErr error
	for batch := range slices.Chunk(versionIDs, versionLookupBatchSize) {
		found, err := mrDefaultClient.Versions.GetMultiple(batch)
		if err != nil {
			lookupErr = err
			continue
		}
		for _, version := range found {
			if version != nil && version.ID != nil {
				versions[*version.ID] = version
			}
		}
	}

	var unchecked []string
	for _, e := range unrecorded {
		data, _ := modrinthUpdateData(e.mod)
		version, ok := versions[data.InstalledVersion]
		if !ok {
			unchecked = append(unchecked, e.name)
			continue
		}
		e.mod.Dependencies = buildDependencyList(version)
	}
	if len(unchecked) > 0 {
		reason := ""
		if lookupErr != nil {
			reason = fmt.Sprintf(" (%v)", lookupErr)
		}
		v.warnf(packEntry, "dependencies not checked for %d %s, which couldn't be looked up on Modrinth%s: %s",
			len(unchecked), changelog.Plural(len(unchecked), "mod"), reason, listNames(unchecked, 5))
	}
}

func listNames(names []string, limit int) string {
	if len(names) <= limit {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:limit], ", "), len(names)-limit)
}

// projectNames finds the names of Modrinth projects, for showing instead of their IDs. A project it can't find the name
// of is shown by its ID.
func projectNames(ids []string) map[string]string {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		names[id] = id
	}
	if len(ids) == 0 {
		return names
	}
	if projects, err := getProjects(ids); err == nil {
		for _, p := range projects {
			if p.ID != nil && p.Title != nil {
				names[*p.ID] = *p.Title
			}
		}
	}
	return names
}

func (v *validation) print() {
	for _, path := range slices.Sorted(maps.Keys(v.subjects)) {
		s := v.subjects[path]
		heading := ui.Bold.Sprint(ui.Printable(s.name))
		if s.path != "" && s.path != s.name {
			heading += " " + ui.Muted.Sprintf("(%s)", ui.Printable(s.path))
		}
		fmt.Println(heading + ":")

		for _, sev := range []severity{severityError, severityWarning} {
			for _, p := range s.problems {
				if p.severity != sev {
					continue
				}
				if sev == severityError {
					ui.Error.Printf("  error: %s\n", ui.Printable(p.message))
				} else {
					ui.Warning.Printf("  warning: %s\n", ui.Printable(p.message))
				}
			}
		}
		fmt.Println()
	}

	errs, warns := v.errors(), v.warnings()
	switch {
	case errs > 0:
		ui.Error.Printf("Found %d %s and %d %s in %d %s.\n", errs, changelog.Plural(errs, "error"), warns, changelog.Plural(warns, "warning"), v.mods, changelog.Plural(v.mods, "mod"))
	case warns > 0:
		ui.Warning.Printf("No errors, but %d %s.\n", warns, changelog.Plural(warns, "warning"))
	case v.mods == 0:
		ui.Info.Println("The pack has no mods to check.")
	case v.mods == 1:
		ui.Success.Println("The mod is valid!")
	default:
		ui.Success.Printf("All %d mods are valid!\n", v.mods)
	}
}

func init() {
	cmd.Add(validateCmd)
}
