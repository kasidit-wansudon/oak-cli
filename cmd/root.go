package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "oak-cli",
	Short: "oak-cli — A CLI tool built with Cobra",
	Long:  `oak-cli is a command-line interface scaffolded with Cobra for managing oak workflows.`,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("Welcome to oak-cli. Use --help to see available commands.")
	},
}

// Execute runs the root command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().BoolP("verbose", "v", false, "Enable verbose output")
}
