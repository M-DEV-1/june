package cmd

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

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
		profile, address := filepath.Join(config.DataDir(), "browser"), strings.ToLower(args[0])
		if !strings.Contains(address, "://") {
			address = "https://" + address
		}
		u, err := url.Parse(address)
		if err != nil {
			return err
		}
		site := browser.Site(u.Hostname())
		if browser.Logins(profile)[site] == browser.Forgotten {
			return fmt.Errorf("June knows no sign-in for %s", args[0])
		}
		return browser.SetLogin(profile, site, browser.Forgotten)
	},
}

func init() {
	loginsCmd.AddCommand(forgetLoginCmd)
	rootCmd.AddCommand(loginsCmd)
}
