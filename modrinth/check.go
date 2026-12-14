package modrinth

import (
	"maps"
	"slices"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
)

// Check and Fixes are what "packwiz validate" and "packwiz fix" find and would do, returned instead of printed or asked.

// Problem is something wrong with a mod, or with the pack.
type Problem struct {
	// Error is whether it makes the pack fail to work, where a warning is about something that doesn't stop it working
	Error   bool
	Message string
}

// Finding is what is wrong with one metadata file, or with the pack as a whole.
type Finding struct {
	// Name is what the mod is called, or "The pack"
	Name string
	// Path is where the mod's metadata file is in the index, or "" for the pack
	Path string
	// Problems are the errors first and then the warnings, each in the order they were found
	Problems []Problem
}

// Check is what validating a pack found.
type Check struct {
	// Mods is how many metadata files the pack has, however many of them could be read
	Mods int
	// Findings are the mods, and the pack, that have anything wrong with them, in the order of their paths, the pack first
	Findings         []Finding
	Errors, Warnings int
	// Notices are what the lookups said, in plain text.
	Notices []string

	pack  core.Pack
	index core.Index
	v     *validation
}

// CheckPack checks the pack as "packwiz validate" does, looking up on Modrinth what mods that record no dependencies
// depend on, and changes nothing.
func CheckPack(pack core.Pack, index core.Index) *Check {
	var v *validation
	notices := notice.Collect(func() { v = validatePack(pack, index) })
	return newCheck(pack, index, v, notices)
}

func newCheck(pack core.Pack, index core.Index, v *validation, notices []notice.Notice) *Check {
	c := &Check{Mods: v.mods, Errors: v.errors(), Warnings: v.warnings(), pack: pack, index: index, v: v}
	for _, n := range notices {
		if n.Level != notice.Muted {
			c.Notices = append(c.Notices, n.Text)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(v.subjects)) {
		s := v.subjects[path]
		f := Finding{Name: s.name, Path: s.path}
		for _, sev := range []severity{severityError, severityWarning} {
			for _, p := range s.problems {
				if p.severity == sev {
					f.Problems = append(f.Problems, Problem{Error: sev == severityError, Message: p.message})
				}
			}
		}
		c.Findings = append(c.Findings, f)
	}
	return c
}

// FixedFile is what fixing the pack does to one metadata file.
type FixedFile struct {
	Name string
	// Path is where the file is in the index
	Path string
	// Lines say what is done to it, a line for each thing
	Lines []string
}

// Fixes is what fixing a pack would do about what was found in it, which isn't done until Apply is called.
type Fixes struct {
	// Files are the metadata files that would be made or changed, in the order of their paths
	Files []FixedFile
	// Pack are the changes to pack.toml, a line for each
	Pack []string
	// Skipped is what could have been fixed but couldn't, and why
	Skipped []string
	// Notices are what the lookups said as they went, in plain text
	Notices []string

	plan *fixPlan
}

// PlanFixes works out what "packwiz fix" would change, without changing it. It needs the network.
func (c *Check) PlanFixes() *Fixes {
	var plan *fixPlan
	notices := notice.Collect(func() { plan = planFixes(c.pack, c.index, c.v) })

	f := &Fixes{Skipped: plan.skipped, plan: plan}
	for _, n := range notices {
		if n.Level != notice.Muted {
			f.Notices = append(f.Notices, n.Text)
		}
	}
	for _, change := range plan.changes {
		f.Files = append(f.Files, FixedFile{Name: change.name, Path: change.path, Lines: change.describe()})
	}
	for _, change := range plan.packChanges {
		for _, entry := range change.remove {
			f.Pack = append(f.Pack, "config-files: remove "+entry+" from "+change.name+", which matches no file in the pack")
		}
	}
	return f
}

// Empty is whether there is nothing to do.
func (f *Fixes) Empty() bool { return f.plan.empty() }

// Apply makes the changes and saves the index and pack. It reads the pack again, and leaves alone, with an error, a file
// whose side is no longer what it was planned from, and skips, with a notice, a dependency the pack has gained since. Nothing else is compared. What it said is added to
// Notices. It returns how many files were changed and an error for those that weren't; one that fails doesn't stop the others.
func (f *Fixes) Apply() (changed int, err error) {
	pack, err := core.LoadPack()
	if err != nil {
		return 0, err
	}
	index, err := pack.LoadIndex()
	if err != nil {
		return 0, err
	}
	notices := notice.Collect(func() { changed, err = f.plan.apply(&pack, &index) })
	for _, n := range notices {
		if n.Level != notice.Muted {
			f.Notices = append(f.Notices, n.Text)
		}
	}
	return changed, err
}
