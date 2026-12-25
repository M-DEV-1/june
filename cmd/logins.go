package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"june/internal/browser"
	"june/internal/config"
)

var loginsCmd = &cobra.Command{
	Use:   "logins",
	Short: "List the sites June's browser is signed in to",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, _ []string) {
		for site, kind := range browser.Logins(filepath.Join(config.DataDir(), "browser")) {
			if kind != browser.Forgotten {
				fmt.Fprintln(cmd.OutOrStdout(), site, kind)
			}
		}
	},
}

var forgetLoginCmd = &cobra.Command{
	Use:   "forget <site>",
	Short: "Forget a site and remove its cookies from June's browser",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return browser.SetLogin(filepath.Join(config.DataDir(), "browser"), args[0], browser.Forgotten)
	},
}

func init() {
	loginsCmd.AddCommand(forgetLoginCmd)
	rootCmd.AddCommand(loginsCmd)
}
