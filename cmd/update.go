package cmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/evictedcucumber/packwiz/cmdshared"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var UpdateCmd = &cobra.Command{
	Use:     "update [name]",
	Short:   "Update a mod, or all of them with --all",
	Long:    "Update a mod, or all of them with --all. The exit status is 1 if a check or an update failed.\n\n" + modRefHelp,
	Aliases: []string{"upgrade"},
	Args: func(cmd *cobra.Command, args []string) error {
		if all, _ := cmd.Flags().GetBool("all"); all && len(args) > 0 {
			return errors.New("a mod can't be given with --all")
		}
		return cobra.MaximumNArgs(1)(cmd, args)
	},
	Run: func(cmd *cobra.Command, args []string) {
		// TODO: --check flag?
		// TODO: specify multiple files to update at once?

		ui.Muted.Println("Loading modpack...")
		pack, err := core.LoadPack()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		index, err := pack.LoadIndex()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}

		var ok bool
		if viper.GetBool("update.all") {
			ok = updateAll(pack, index)
		} else {
			if len(args) < 1 || len(args[0]) == 0 {
				ui.Error.For(os.Stderr).Println("Must specify a valid file, or use the --all flag!")
				os.Exit(1)
			}
			ok = updateOne(pack, index, args[0])
		}
		if !ok {
			os.Exit(1)
		}
	},
}

// failUpdate says what went wrong with an update, on stderr.
func failUpdate(format string, args ...any) {
	ui.Error.For(os.Stderr).Printf(format+"\n", args...)
}

// updateAll is "packwiz update --all", and reports whether everything went well: no check and no update failed.
func updateAll(pack core.Pack, index core.Index) bool {
	ui.Muted.Println("Reading metadata files...")
	mods, err := index.LoadAllMods()
	if err != nil {
		failUpdate("Failed to update all files: %v", err)
		return false
	}

	ui.Muted.Println("Checking for updates...")
	search := FindUpdates(pack, mods, nil)
	for _, mod := range search.Unsupported {
		ui.Warning.Printf("A supported update system for \"%s\" cannot be found.\n", ui.Printable(mod.Name))
	}
	for _, failure := range search.Failures {
		failUpdate("Failed to check updates for %s: %s", ui.Printable(failure.Name), ui.Printable(failure.Err.Error()))
	}
	for _, mod := range search.Pinned {
		ui.Muted.Printf("Update skipped for pinned mod %s\n", ui.Printable(mod.Name))
	}
	checksOK := search.FailedChecks() == 0

	if len(search.Offers) == 0 {
		if !checksOK {
			// Not knowing whether a file has an update isn't being up to date
			noun := "files"
			if search.FailedChecks() == 1 {
				noun = "file"
			}
			ui.Warning.Printf("No updates found, but %d %s could not be checked.\n", search.FailedChecks(), noun)
			return false
		}
		ui.Success.Println("All files are up to date!")
		return true
	}

	ui.Bold.Println("Updates found:")
	for _, offer := range search.Offers {
		fmt.Printf("%s: %s\n", ui.Bold.Sprint(ui.Printable(offer.Mod.Name)), StyleUpdate(ui.Printable(offer.Change)))
	}

	if !cmdshared.PromptYesNo("Do you want to update? [Y/n]: ") {
		ui.Warning.Println("Cancelled!")
		return checksOK
	}

	updated, errs := ApplyUpdates(&index, search.Offers)
	for _, err := range errs {
		failUpdate("%s", ui.Printable(err.Error()))
	}
	// What was updated is saved even if the rest wasn't
	if len(updated) > 0 {
		if err := pack.SaveIndex(index); err != nil {
			failUpdate("%v", err)
			return false
		}
	}
	if len(errs) > 0 {
		ui.Warning.Printf("%d of %d updates failed.\n", len(errs), len(search.Offers))
		return false
	}
	ui.Success.Println("Files updated!")
	return checksOK
}

// updateOne is "packwiz update <name>", and reports whether it went well.
func updateOne(pack core.Pack, index core.Index, ref string) bool {
	modPath := findMod(index, ref)
	mod, err := core.LoadMod(modPath)
	if err != nil {
		failUpdate("%v", err)
		return false
	}
	name := ui.Printable(mod.Name)
	if mod.Pin {
		failUpdate("Version is pinned; run the unpin command to allow updating")
		return false
	}

	search := FindUpdates(pack, []*core.Mod{&mod}, nil)
	switch {
	case len(search.Unsupported) > 0:
		// TODO: use file name instead of Name when len(Name) == 0 in all places?
		failUpdate("A supported update system for \"%s\" cannot be found.", name)
		return false
	case len(search.Failures) > 0:
		failUpdate("Failed to check updates for %s: %s", name, ui.Printable(search.Failures[0].Err.Error()))
		return false
	case len(search.Offers) == 0:
		ui.Success.Printf("\"%s\" is already up to date!\n", ui.Bold.Sprint(name))
		return true
	}

	// Offers come in the order of the sources' names, so the same source answers every time
	offer := search.Offers[0]
	ui.Info.Printf("Update available: %s\n", StyleUpdate(ui.Printable(offer.Change)))
	if _, errs := ApplyUpdates(&index, []UpdateOffer{offer}); len(errs) > 0 {
		failUpdate("%s", ui.Printable(errs[0].Error()))
		return false
	}
	if err := pack.SaveIndex(index); err != nil {
		failUpdate("%v", err)
		return false
	}
	ui.Success.Printf("\"%s\" updated!\n", ui.Bold.Sprint(name))
	return true
}

// StyleUpdate shows what an updater says an update is, which is usually "old -> new", with the old and the new set apart
func StyleUpdate(update string) string {
	from, to, ok := strings.Cut(update, " -> ")
	if !ok {
		return update
	}
	return ui.Transition(from, to)
}

func init() {
	UpdateCmd.Flags().BoolP("all", "a", false, "Update all mods")
	_ = viper.BindPFlag("update.all", UpdateCmd.Flags().Lookup("all"))
}
