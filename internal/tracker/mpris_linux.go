//go:build linux

package tracker

import (
	"context"
	"strings"

	"github.com/godbus/dbus/v5"
)

// mprisPrefix is the well-known bus name prefix every MPRIS-compliant media player registers under (browsers, Spotify, VLC, mpv, video-call clients, etc).
const mprisPrefix = "org.mpris.MediaPlayer2."

// mediaPlaying reports whether a media player on the session bus is playing in the given window, whose moving pictures hold no text worth reading. Music playing behind another window does not count.
// Best-effort: any D-Bus error yields false rather than propagating — this must never fail a capture tick.
func mediaPlaying(ctx context.Context, act Activity) bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}

	var names []string
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return false
	}

	for _, name := range names {
		if ctx.Err() != nil {
			return false
		}
		if !strings.HasPrefix(name, mprisPrefix) {
			continue
		}
		player := conn.Object(name, "/org/mpris/MediaPlayer2")
		if status, _ := playerProperty(ctx, player, "PlaybackStatus").(string); status != "Playing" {
			continue
		}
		meta, _ := playerProperty(ctx, player, "Metadata").(map[string]dbus.Variant)
		playing, _ := meta["xesam:title"].Value().(string)
		if playsIn(act, strings.TrimPrefix(name, mprisPrefix), playing) {
			return true
		}
	}
	return false
}

// playerProperty reads one property of a media player. Output: its value, or nil when the player did not answer.
func playerProperty(ctx context.Context, player dbus.BusObject, name string) any {
	var value dbus.Variant
	if err := player.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.mpris.MediaPlayer2.Player", name).Store(&value); err != nil {
		return nil
	}
	return value.Value()
}

// playsIn reports whether what a player plays is shown in a window. Input: the window, the player's name on the bus, and the title of what it plays. Output: true when the window's title holds that title, or when the player gives none and is named like the window's application.
func playsIn(act Activity, player, playing string) bool {
	if playing = strings.TrimSpace(playing); playing != "" {
		return strings.Contains(strings.ToLower(act.Title), strings.ToLower(playing))
	}
	name, _, _ := strings.Cut(player, ".")
	return name != "" && strings.Contains(strings.ToLower(act.App), strings.ToLower(name))
}
