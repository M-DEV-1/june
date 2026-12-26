package tracker

import "testing"

// TestLastWindow_ForgottenWhenItMayNoLongerBeBehindJune checks which window is still "now" after each thing the tick loop can see next.
func TestLastWindow_ForgottenWhenItMayNoLongerBeBehindJune(t *testing.T) {
	cases := map[string]struct {
		next Activity
		want string
	}{
		"June keeps it":                  {Activity{App: "june", Title: "June"}, "Editor"},
		"the shell keeps it":             {Activity{App: windowsShell, Title: "Unknown"}, "Editor"},
		"another window replaces it":     {Activity{App: "Browser", Title: "docs"}, "Browser"},
		"a blocked window clears it":     {Activity{App: "Vault", Title: "keys"}, ""},
		"an unnamed window clears it":    {*Normalize("", ""), ""},
		"a failed window read clears it": {Activity{}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := &Daemon{blocklist: []string{"vault"}}
			d.noteWindow(Activity{App: "Editor", Title: "main"})
			d.noteWindow(c.next)
			if got, _ := d.LastWindow(); got.App != c.want {
				t.Errorf("LastWindow = %q, want %q", got.App, c.want)
			}
		})
	}
}
