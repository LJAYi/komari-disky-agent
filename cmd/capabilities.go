package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/komari-monitor/komari-agent/extensions"
	"github.com/spf13/cobra"
)

var capabilitiesCmd = &cobra.Command{
	Use:   "capabilities",
	Short: "Print agent and extension provider capabilities",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := loadConfiguration(); err != nil {
			return err
		}
		if !flags.DisableExtensions {
			if err := configureExtensionProviders(); err != nil {
				return err
			}
		}
		payload, err := json.MarshalIndent(extensions.Manifest(extensions.DefaultRegistry), "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(payload))
		return err
	},
}

func init() {
	RootCmd.AddCommand(capabilitiesCmd)
}
