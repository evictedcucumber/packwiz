package cmd

import (
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"github.com/spf13/cobra"
)

func markModAsDependency(args []string, isDependency bool) {
	name := editMod(args[0], func(m *core.Mod) { m.AddedAsDependency = isDependency })
	message := "marked as a dependency"
	if !isDependency {
		message = "marked as a main mod"
	}
	ui.Success.Printf("%s %s successfully!\n", ui.Bold.Sprint(name), message)
}

var MarkDependencyCmd = &cobra.Command{
	Use:   "mark-dependency",
	Short: "Mark a mod as having been added as a dependency of another mod, rather than a main mod",
	Long:  "Mark a mod as having been added as a dependency of another mod, rather than a main mod.\n\n" + modRefHelp,
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		markModAsDependency(args, true)
	},
}

var UnmarkDependencyCmd = &cobra.Command{
	Use:   "unmark-dependency",
	Short: "Mark a mod as a main mod, rather than a dependency of another mod",
	Long:  "Mark a mod as a main mod, rather than a dependency of another mod.\n\n" + modRefHelp,
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		markModAsDependency(args, false)
	},
}
