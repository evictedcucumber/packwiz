package utils

import (
	"github.com/evictedcucumber/packwiz/cmd"
	"github.com/spf13/cobra"
)

var utilsCmd = &cobra.Command{
	Use:   "utils",
	Short: "Utilities for managing packwiz itself",
}

func init() {
	cmd.Add(utilsCmd)
}
