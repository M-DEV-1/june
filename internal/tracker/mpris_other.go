//go:build !linux

package tracker

import "context"

// mediaPlaying is a no-op off Linux — MPRIS is a Linux session-bus convention, and the only other platform has no OCR to keep off a video.
func mediaPlaying(context.Context, Activity) bool {
	return false
}
