package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/wow-look-at-my/file-linker/internal/config"
)

var checkCmd = &cobra.Command{
	Use:   "check",
	Short: "Check the config file and print it with the defaults applied",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.Load(configPath)
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(cfg, "", "\t")
		if err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(checkCmd)
}
