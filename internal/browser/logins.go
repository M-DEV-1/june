package browser

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"june/internal/util"

	_ "modernc.org/sqlite"
)

// Site is the registrable domain of a host, the unit the owner agrees to. An IP address or a bare name stands for itself, and a public suffix such as github.io is no site, so "".
func Site(host string) string {
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return host
	}
	site, _ := publicsuffix.EffectiveTLDPlusOne(host)
	return site
}

func loginsFile(profile string) string { return filepath.Join(profile, "brave-logins.json") }

// The kinds of sign-in June's browser holds for a site; forgotten is waiting for its cookies to be removed.
const Brave, Window, Forgotten = "brave", "window", ""

// Logins lists the sites June's browser is signed in to, and how.
func Logins(profile string) map[string]string {
	sites := map[string]string{}
	raw, _ := os.ReadFile(loginsFile(profile))
	_ = json.Unmarshal(raw, &sites)
	return sites
}

// SetLogin records how June's browser is signed in to a site.
func SetLogin(profile, site, kind string) error {
	sites := Logins(profile)
	sites[site] = kind
	return saveLogins(profile, sites)
}

func saveLogins(profile string, sites map[string]string) error {
	raw, err := json.MarshalIndent(sites, "", "  ")
	if err != nil {
		return err
	}
	if err := util.MkdirPrivate(profile); err != nil {
		return err
	}
	return util.WriteFileAtomic(loginsFile(profile), raw, 0o600)
}

// Agreed reports whether the owner has agreed to lend this site's Brave login.
func (t *Tab) Agreed(site string) bool { return Logins(t.b.profile)[site] == Brave }

// SignedIn reports whether June's browser is signed in to a site, so that its pages may hold private things.
func (t *Tab) SignedIn(site string) bool { return Logins(t.b.profile)[site] != Forgotten }

// Agree records the owner's yes for a site.
func (t *Tab) Agree(site string) error { return SetLogin(t.b.profile, site, Brave) }

// Host is the host of the page the tab is on, or "" when it is on no web page.
func (t *Tab) Host(ctx context.Context) string {
	address, _ := get[string](ctx, t, "Runtime.evaluate", map[string]any{"expression": "location.href"}, "result", "value")
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.Hostname()
}

// UseBraveLogin copies one site's cookies from the owner's Brave into June's browser, which keeps the dated ones in its profile folder, private to the owner.
func (t *Tab) UseBraveLogin(ctx context.Context, site string) error {
	cookies, err := braveCookies(ctx, site)
	if err != nil {
		return err
	}
	if len(cookies) == 0 {
		return errors.New("Brave holds no cookies for this site")
	}
	if err := t.ready(ctx); err != nil {
		return err
	}
	return t.call(ctx, "Storage.setCookies", map[string]any{"cookies": cookies}, nil)
}

// recordSignIns marks every site that got a cookie in June's profile since the sign-in window opened.
func (b *Browser) recordSignIns(since time.Time) error {
	sites := Logins(b.profile)
	found, _ := filepath.Glob(filepath.Join(b.profile, "Default", "Cookies"))
	network, _ := filepath.Glob(filepath.Join(b.profile, "Default", "Network", "Cookies"))
	var failed error
	for _, path := range append(found, network...) {
		hosts, err := newCookieHosts(path, since)
		failed = errors.Join(failed, err)
		for _, host := range hosts {
			if site := Site(strings.TrimPrefix(host, ".")); site != "" && sites[site] != Brave {
				sites[site] = Window
			}
		}
	}
	return errors.Join(failed, saveLogins(b.profile, sites))
}

// newCookieHosts lists the hosts that got a cookie in a browser's cookie file since a moment, waiting briefly for a browser that is still writing it.
func newCookieHosts(path string, since time.Time) ([]string, error) {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// The browser counts microseconds from 1601.
	rows, err := db.Query(`SELECT DISTINCT host_key FROM cookies WHERE creation_utc >= ?`, since.UnixMicro()+11644473600e6)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var host string
		if err := rows.Scan(&host); err != nil {
			return hosts, err
		}
		hosts = append(hosts, host)
	}
	return hosts, rows.Err()
}

// dropWithdrawn removes the cookies of forgotten sites from June's browser, then forgets those sites.
func (b *Browser) dropWithdrawn(ctx context.Context, r *running) error {
	sites := Logins(b.profile)
	var held struct {
		Cookies []map[string]any `json:"cookies"`
	}
	for site, kind := range sites {
		if kind != Forgotten {
			continue
		}
		// A page session is not needed: the browser's own Storage domain reads and writes every cookie.
		if err := r.call(ctx, "", "Storage.getCookies", nil, &held); err != nil {
			return err
		}
		var gone []map[string]any
		for _, c := range held.Cookies {
			if domain, _ := c["domain"].(string); Site(strings.TrimPrefix(domain, ".")) == site {
				// Setting a cookie that has already expired deletes it.
				c["expires"] = 1
				gone = append(gone, c)
			}
		}
		if len(gone) > 0 {
			if err := r.call(ctx, "", "Storage.setCookies", map[string]any{"cookies": gone}, nil); err != nil {
				return err
			}
		}
		delete(sites, site)
		if err := saveLogins(b.profile, sites); err != nil {
			return err
		}
	}
	return nil
}
