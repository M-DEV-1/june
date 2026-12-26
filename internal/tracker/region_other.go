//go:build !linux

package tracker

import "context"

// Region cannot tell the part of a page around a field on this system yet.
func Region(context.Context, string) (name, text string) { return "", "" }
