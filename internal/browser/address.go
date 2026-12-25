package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// sharedRange is the carrier and VPN address range, which the standard library does not count as private.
var sharedRange = netip.MustParsePrefix("100.64.0.0/10")

// CheckAddress says why a page or a request may not be loaded, or nil. Input: the address and the owner's own words for the task, which may name a private address to allow it.
func CheckAddress(ctx context.Context, raw, task string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("only http and https addresses can be opened")
	}
	if namesHost(task, u.Host) {
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil {
		return fmt.Errorf("%s could not be found", u.Hostname())
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedRange.Contains(ip) {
			return fmt.Errorf("%s is on this computer or a private network, which is only opened when the owner names it in the task", u.Host)
		}
	}
	return nil
}

// namesHost reports whether the task names this exact host and port.
func namesHost(task, host string) bool {
	return slices.ContainsFunc(addresses(task), func(u *url.URL) bool { return strings.EqualFold(u.Host, host) })
}

// addresses reads the words of a task that could be web addresses, with or without their scheme.
func addresses(task string) []*url.URL {
	var found []*url.URL
	for _, word := range strings.Fields(task) {
		word = strings.Trim(word, `"'<>(),.;!?`)
		if !strings.Contains(word, "://") {
			word = "http://" + word
		}
		if u, err := url.Parse(word); err == nil && u.Host != "" {
			found = append(found, u)
		}
	}
	return found
}
