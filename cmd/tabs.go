package cmd

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"june/internal/ipctoken"
	"june/internal/tabs"
)

var tabsCmd = &cobra.Command{
	Use:   "tabs",
	Short: "Set up the browser extension that lets June read the sites you allow",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		dir, err := tabs.Dir()
		if err != nil {
			return err
		}
		if err := tabs.Install(dir); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), `The extension is in %s. In Brave or Chrome:
1. Open chrome://extensions, turn on Developer mode, press "Load unpacked" and choose that folder.
2. Open the site June may read, press the "June tab reader" button and allow it. Press it again to stop.
So that the browser does not put the site to sleep, add it under chrome://settings/performance, "Always keep these sites active".
After an update of June, run june tabs again and press reload on the extension.
`, dir)
		return nil
	},
}

// tabsRoute is POST /tabs behind the extension's own token, read each time because `june tabs` may make it while the daemon runs; without one every request is refused. Input: which sites June may not see now, and what takes the news.
func tabsRoute(excluded func(site string) bool, found func(tabs.News)) http.HandlerFunc {
	take := tabs.Handler(excluded, found)
	return func(w http.ResponseWriter, r *http.Request) {
		dir, _ := tabs.Dir()
		token, _ := ipctoken.Read(tabs.TokenPath(dir))
		requireIPCToken(token, take)(w, r)
	}
}

func init() { rootCmd.AddCommand(tabsCmd) }
