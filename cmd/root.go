package cmd

import (
	"errors"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var rootCmd = &cobra.Command{
	Use:   "packwiz",
	Short: "A command line tool for creating Minecraft modpacks",
}

// Execute starts the root command for packwiz
func Execute() {
	// Cobra only runs initConfig for a command that runs, and not to print help or to say a command isn't known, which
	// have to know what the environment and the config file say about colour too
	loadConfig()
	applyColorQuietly()

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// SetDefault sets what running packwiz with no arguments does, and the help that says so (a command package registers it,
// as the commands are: cmd can't import them). Arguments that aren't a command are still an unknown command, not run.
func SetDefault(long string, run func()) {
	rootCmd.Long = long
	rootCmd.Run = func(_ *cobra.Command, _ []string) { run() }
}

// Add adds a new command as a subcommand to packwiz
func Add(newCommand *cobra.Command) {
	rootCmd.AddCommand(newCommand)
}

func init() {
	cobra.OnInitialize(initConfig)

	// Help and usage are coloured for the stream they are written to, and so is what cobra says of an error (see help.go)
	rootCmd.SetUsageFunc(usageFunc)
	rootCmd.SetHelpFunc(helpFunc)
	rootCmd.SetErrPrefix(errPrefix())

	// The pack is always the pack.toml of the current directory; the key is what the rest of packwiz reads it through
	viper.SetDefault("pack-file", "pack.toml")
	viper.SetDefault("color", "auto")
	rootCmd.CompletionOptions.DisableDefaultCmd = true
}

// initConfig loads the config, applies the colour mode and notes the config file in use.
func initConfig() {
	configFile := loadConfig()

	// The config file can set the color option too, so it is applied once that is read
	if err := applyColor(); err != nil {
		ui.Error.For(os.Stderr).Println(err)
		os.Exit(1)
	}
	// On stderr, so that what a command prints for other programs to read is only that
	if configFile != "" {
		ui.Muted.For(os.Stderr).Println("Using config file:", configFile)
	}
}

var (
	configLoaded bool
	configFile   string
)

// loadConfig reads in config file and ENV variables, once, and returns the config file that was found, if there is one.
// Not knowing where the config file would be (no home directory) means having none, so --help still works; a file that
// can't be read is said on stderr and then ignored.
func loadConfig() string {
	if configLoaded {
		return configFile
	}
	configLoaded = true

	// Read in environment variables that match
	viper.SetEnvPrefix("packwiz")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	dir, err := core.GetPackwizLocalStore()
	if err != nil {
		return ""
	}
	viper.AddConfigPath(dir)
	viper.SetConfigName(".packwiz")

	if err := viper.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			ui.Warning.For(os.Stderr).Printf("Ignoring the config file: %s\n", ui.Printable(err.Error()))
		}
		return ""
	}
	configFile = viper.ConfigFileUsed()
	return configFile
}

// applyColorQuietly sets when output is coloured if the environment or the config file says, without saying anything if
// what they say is no mode: initConfig does that for a command that runs. It is for what is printed without one (help,
// and errors in what a command was given).
func applyColorQuietly() {
	_ = applyColor()
}

// applyColor sets when output is coloured, as the color option says.
func applyColor() error {
	mode, err := ui.ParseMode(viper.GetString("color"))
	if err != nil {
		return err
	}
	ui.SetMode(mode)
	// What cobra prefixes its errors with is written once, so it has to be written again for the mode
	rootCmd.SetErrPrefix(errPrefix())
	return nil
}

// Root returns the root command, for tests of what is registered on it from other packages.
func Root() *cobra.Command { return rootCmd }
