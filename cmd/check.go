// check.go holds check.

package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/wow-look-at-my/file-linker/internal/config"
)

var checkCmd = &cobra.Command{
	Use:   "check",
	Short: "Check the config file and print it with the defaults applied",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		ld, err := loader()
		if err != nil {
			return err
		}
		return check(ld, configPath, cmd.OutOrStdout())
	},
}

// check loads the config at path and writes it to w with the defaults applied.
func check(ld *config.Loader, path string, w io.Writer) error {
	cfg, err := ld.Load(path)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "\t")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func init() {
	rootCmd.AddCommand(checkCmd)
}
