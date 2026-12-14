package cmd

import (
	"github.com/spf13/viper"
	"os"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"github.com/spf13/cobra"
)

var refreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Refresh the index file",
	Long: `Refresh the index file to match the files in the pack's folder.

A pack that has the Configured Defaults mod keeps its config, and any other default files, in its configureddefaults
folder. Such a pack tracks only that folder and its metadata files; every other file that isn't a metadata file is left
out of the index, and refresh says how many the index had. .packwizignore can't override this.`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		ui.Muted.Println("Loading modpack...")
		pack, err := core.LoadPack()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		build, err := cmd.Flags().GetBool("build")
		if err == nil && build {
			viper.Set("no-internal-hashes", false)
		} else if viper.GetBool("no-internal-hashes") {
			ui.Info.Println("Note: no-internal-hashes mode is set, no hashes will be saved. Use --build to override this for distribution.")
		}
		index, err := pack.LoadIndex()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		err = index.Refresh()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		err = index.Write()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		err = pack.UpdateIndexHash()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		err = pack.Write()
		if err != nil {
			ui.Error.For(os.Stderr).Println(err)
			os.Exit(1)
		}
		ui.Success.Println("Index refreshed!")
	},
}

func init() {
	rootCmd.AddCommand(refreshCmd)

	refreshCmd.Flags().Bool("build", false, "Only has an effect in no-internal-hashes mode: generates internal hashes for distribution with packwiz-installer")
}
