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

func formatStatus(s Status) string {
	state := map[string]string{
		"PLAYING": "playing", "PAUSED_PLAYBACK": "paused", "STOPPED": "stopped",
		"TRANSITIONING": "loading", "NO_MEDIA_PRESENT": "idle",
	}[s.State]
	if state == "" {
		state = strings.ToLower(s.State)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s, volume %d", state, s.Volume)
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
