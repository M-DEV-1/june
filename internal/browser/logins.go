package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/net/publicsuffix"

	"june/internal/util"
)

// Site is the registrable domain of a host, the unit the owner agrees to; an IP address or a bare name stands for itself.
func Site(host string) string {
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil && net.ParseIP(host) == nil {
		return site
	}
	return host
}

func loginsFile(profile string) string { return filepath.Join(profile, "brave-logins.json") }

// Logins lists the sites the owner has answered for: true is agreed, false is withdrawn and waiting for its cookies to be removed.
func Logins(profile string) map[string]bool {
	sites := map[string]bool{}
	raw, _ := os.ReadFile(loginsFile(profile))
	_ = json.Unmarshal(raw, &sites)
	return sites
}

// SetLogin records that a site's Brave login is agreed to or withdrawn.
func SetLogin(profile, site string, agreed bool) error {
	sites := Logins(profile)
	sites[site] = agreed
	return saveLogins(profile, sites)
}

func saveLogins(profile string, sites map[string]bool) error {
	raw, err := json.MarshalIndent(sites, "", "  ")
	if err != nil {
		return err
	}
	if err := util.MkdirPrivate(profile); err != nil {
		return err
	}
	return util.WriteFileAtomic(loginsFile(profile), raw, 0o600)
}

// Agreed reports whether the owner has agreed to this site.
func (t *Tab) Agreed(site string) bool { return Logins(t.b.profile)[site] }

// Agree records the owner's yes for a site.
func (t *Tab) Agree(site string) error { return SetLogin(t.b.profile, site, true) }

// Site is the site of the page the tab is on, or "" when it is on no web page.
func (t *Tab) Site(ctx context.Context) string {
	address, _ := get[string](ctx, t, "Runtime.evaluate", map[string]any{"expression": "location.href"}, "result", "value")
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return Site(u.Hostname())
}

// UseBraveLogin copies one site's cookies from the owner's Brave into June's browser, in memory only.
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

// dropWithdrawn removes the cookies of withdrawn sites from June's browser, then forgets those sites.
func (b *Browser) dropWithdrawn(ctx context.Context, r *running) error {
	sites := Logins(b.profile)
	var held struct {
		Cookies []map[string]any `json:"cookies"`
	}
	for site, agreed := range sites {
		if agreed {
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
