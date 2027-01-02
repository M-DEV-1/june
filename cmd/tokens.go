package cmd

import (
	"fmt"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"june/internal/config"
	"june/internal/db"
)

// tokensCmd is "june tokens". A row marked ~ holds at least one estimate.
var tokensCmd = &cobra.Command{
	Use:   "tokens",
	Short: "Show the tokens June used today and in the last 7 days, by what they were for (~ is an estimate)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		store, err := db.New(filepath.Join(config.DataDir(), "db"))
		if err != nil {
			return err
		}
		defer store.Close()
		for _, days := range []int{1, 7} {
			rows, err := store.TokenPurposesSince(cmd.Context(), db.DayStart(time.Now()).AddDate(0, 0, 1-days))
			if err != nil {
				return err
			}
			total := 0
			for _, r := range rows {
				total += r.TotalTokens
			}
			t := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', tabwriter.AlignRight)
			title := "Today"
			if days > 1 {
				title = fmt.Sprintf("Last %d days", days)
			}
			fmt.Fprintf(t, "%s\tcalls\tin\tcached\tout\tshare\t\n", title)
			for _, r := range rows {
				if r.Estimated > 0 {
					r.Purpose = "~" + r.Purpose
				}
				fmt.Fprintf(t, "%s\t%d\t%d\t%d\t%d\t%d%%\t\n", r.Purpose, r.Calls, r.InputTokens, r.CachedInputTokens, r.OutputTokens, r.TotalTokens*100/max(total, 1))
			}
			t.Flush()
		}
		return nil
	},
}

func init() { rootCmd.AddCommand(tokensCmd) }
