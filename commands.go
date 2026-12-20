package main

import (
	"fmt"
	"strconv"
	"strings"
)

// run executes one plugin command and returns the text the CLI prints.
func run(d Device, cmd string, args []string) (string, error) {
	switch cmd {
	case "status":
		s, err := d.Status()
		if err != nil {
			return "", err
		}
		return formatStatus(s), nil
	case "play":
		return "ok", d.Play()
	case "pause":
		return "ok", d.Pause()
	case "toggle":
		s, err := d.Status()
		if err != nil {
			return "", err
		}
		if s.State == "PLAYING" || s.State == "TRANSITIONING" {
			return "paused", d.Pause()
		}
		return "playing", d.Play()
	case "stop":
		return "ok", d.Stop()
	case "next":
		return "ok", d.Next()
	case "prev":
		return "ok", d.Prev()
	case "vol":
		cur, err := d.Volume()
		if err != nil {
			return "", err
		}
		if len(args) == 0 {
			return strconv.Itoa(cur), nil
		}
		v, err := parseVolume(args[0], cur)
		if err != nil {
			return "", err
		}
		return strconv.Itoa(min(max(v, 0), 100)), d.SetVolume(v)
	case "mute":
		muted, err := d.Mute()
		if err != nil {
			return "", err
		}
		want := !muted
		if len(args) > 0 {
			switch strings.ToLower(args[0]) {
			case "on", "1", "true":
				want = true
			case "off", "0", "false":
				want = false
			default:
				return "", fmt.Errorf("wiim: mute expects on or off: %q", args[0])
			}
		}
		if err := d.SetMute(want); err != nil {
			return "", err
		}
		if want {
			return "muted", nil
		}
		return "unmuted", nil
	}
	return "", fmt.Errorf("wiim: unknown command %q", cmd)
}

// parseVolume accepts an absolute level (40) or a relative step (+5, -5).
func parseVolume(arg string, cur int) (int, error) {
	n, err := strconv.Atoi(arg)
	if err != nil {
		return 0, fmt.Errorf("wiim: volume must be a number, +N or -N: %q", arg)
	}
	if strings.HasPrefix(arg, "+") || strings.HasPrefix(arg, "-") {
		return cur + n, nil
	}
	return n, nil
}

func statusState(raw string) string {
	if s, ok := map[string]string{
		"PLAYING": "playing", "PAUSED_PLAYBACK": "paused", "STOPPED": "stopped",
		"TRANSITIONING": "loading", "NO_MEDIA_PRESENT": "idle",
	}[raw]; ok {
		return s
	}
	return strings.ToLower(raw)
}

func formatStatus(s Status) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, volume %d", statusState(s.State), s.Volume)
	if s.Title != "" {
		fmt.Fprintf(&b, "\n%s", s.Title)
		if s.Artist != "" {
			fmt.Fprintf(&b, " - %s", s.Artist)
		}
		if s.Album != "" {
			fmt.Fprintf(&b, " (%s)", s.Album)
		}
	}
	if s.Duration != "" && s.Duration != "0:00:00" {
		fmt.Fprintf(&b, "\n%s / %s", s.Position, s.Duration)
	}
	return b.String()
}

// formatStatusLine formats the device status on one line for the TUI status bar.
func formatStatusLine(s Status) string {
	var b strings.Builder
	fmt.Fprintf(&b, "wiim: %s · vol %d", statusState(s.State), s.Volume)
	if s.Title != "" {
		b.WriteString(" · ")
		if s.Artist != "" {
			fmt.Fprintf(&b, "%s - ", s.Artist)
		}
		b.WriteString(s.Title)
	}
	if s.Duration != "" && s.Duration != "0:00:00" {
		fmt.Fprintf(&b, " (%s/%s)", s.Position, s.Duration)
	}
	return b.String()
}
