package cmd

import (
	"fmt"

	"github.com/komari-monitor/komari-agent/update"
	"github.com/spf13/cobra"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print build identity",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "version: %s\ncommit: %s\nbuild_time: %s\n",
			update.CurrentVersion, update.BuildCommit, update.BuildTime)
		return err
	},
}

func init() { RootCmd.AddCommand(versionCmd) }
