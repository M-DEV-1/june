//go:build !linux

package browser

import (
	"context"
	"errors"
)

// HasBrave is false here: Windows' app-bound encryption and macOS' keychain are not handled, so June offers the sign-in window.
func HasBrave() bool { return false }

func braveCookies(context.Context, string) ([]map[string]any, error) {
	return nil, errors.New("taking a login from Brave works on Linux only")
}
