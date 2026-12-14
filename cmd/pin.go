package cmd

import (
	"os"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"github.com/spf13/cobra"
)

// editMod finds the mod ref names, changes it with edit and saves it, the index and the pack, so that the index hash
// follows the change. It returns the mod's name, and ends the command with the reason if anything goes wrong.
func editMod(ref string, edit func(*core.Mod)) string {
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
	mod, err := core.LoadMod(findMod(index, ref))
	if err != nil {
		ui.Error.For(os.Stderr).Println(err)
		os.Exit(1)
	}
	edit(&mod)
	if err := index.SaveMod(&mod); err != nil {
		ui.Error.For(os.Stderr).Println(err)
		os.Exit(1)
	}
	if err := pack.SaveIndex(index); err != nil {
		ui.Error.For(os.Stderr).Println(err)
		os.Exit(1)
	}
	return ui.Printable(mod.Name)
}

func pinMod(args []string, pinned bool) {
	name := editMod(args[0], func(m *core.Mod) { m.Pin = pinned })
	message := "pinned"
	if !pinned {
		message = "unpinned"
	}
	ui.Success.Printf("%s %s successfully!\n", ui.Bold.Sprint(name), message)
}

var PinCmd = &cobra.Command{
	Use:     "pin",
	Short:   "Pin a mod so it does not get updated automatically",
	Long:    "Pin a mod so it does not get updated automatically.\n\n" + modRefHelp,
	Aliases: []string{"hold"},
	Args:    cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		pinMod(args, true)
	},
}

var UnpinCmd = &cobra.Command{
	Use:     "unpin",
	Short:   "Unpin a mod so it receives updates",
	Long:    "Unpin a mod so it receives updates.\n\n" + modRefHelp,
	Aliases: []string{"unhold"},
	Args:    cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		pinMod(args, false)
	},
}
