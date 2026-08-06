package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/komari-monitor/komari-agent/extensions"
	"github.com/spf13/cobra"
)

var collectExtensionsCmd = &cobra.Command{
	Use:   "collect-extensions",
	Short: "Collect enabled extension providers once and print their payloads",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := loadConfiguration(); err != nil {
			return err
		}
		if flags.DisableExtensions {
			return fmt.Errorf("extensions are disabled")
		}
		if err := configureExtensionProviders(); err != nil {
			return err
		}
		result := make(map[string]extensions.Payload)
		for _, provider := range extensions.DefaultRegistry.Providers() {
			descriptor := provider.Descriptor()
			payload, err := provider.Collect(cmd.Context())
			if err != nil {
				return fmt.Errorf("collect %s/%s: %w", descriptor.Name, descriptor.Instance, err)
			}
			result[descriptor.Name+"/"+descriptor.Instance] = payload
		}
		encoded, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(encoded))
		return err
	},
}

func init() { RootCmd.AddCommand(collectExtensionsCmd) }
