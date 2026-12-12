package main

import (
	"fmt"
	"strings"

	cliamp "github.com/espentrydal/cliamp-plugin-wiim/sdk"
)

// A device lookup starts a queue, so it runs as a few short timer steps:
// the host gives each callback 5 seconds.
const (
	lookupTimer = "lookup"
	lookupTries = 8 // one second apart
)

type lookup struct {
	queue    string
	tries    int
	wasMuted bool
	query    string
	trackID  string // album lookups: the track to start at
	loaded   bool   // the queue has tracks; now waiting for the pause to hold
	found    []Result
}

var (
	pending *lookup
	results []Result
)

func screen(s map[string]any) {
	if err := cliamp.Call("ui.screen", s, nil); err != nil {
		message("wiim: " + err.Error())
	}
}

func openSearch(query string) {
	screen(map[string]any{
		"title":   "WiiM: search Qobuz",
		"token":   "search",
		"text":    "The WiiM runs the search with its own Qobuz sign-in. A search stops what the WiiM plays.",
		"fields":  []map[string]any{{"key": "q", "label": "Search", "value": query}},
		"actions": []string{"Search"},
	})
}

func showResults(query string) {
	rows := make([][]string, len(results))
	for i, r := range results {
		rows[i] = []string{r.Title, r.Artist, r.Album}
	}
	screen(map[string]any{
		"title":   fmt.Sprintf("WiiM: %d results for %q", len(results), query),
		"token":   "results",
		"columns": []string{"Title", "Artist", "Album"},
		"rows":    rows,
		"actions": []string{"Play track", "Play from here", "Play album", "New search"},
	})
}

// startLookup mutes the device, starts a SearchUrl queue and polls for its tracks.
func startLookup(d Device, l *lookup, context string) error {
	cancelLookup(d)
	muted, err := d.Mute()
	if err != nil {
		return err
	}
	l.wasMuted = muted
	if !muted {
		if err := d.SetMute(true); err != nil {
			return err
		}
	}
	stopFollowing()
	if err := d.CreateQueue(context); err != nil {
		_ = d.SetMute(muted)
		return err
	}
	pending = l
	return cliamp.Call("timer.every", map[string]any{"id": lookupTimer, "seconds": 1}, nil)
}

func cancelLookup(d Device) {
	if pending == nil {
		return
	}
	_ = cliamp.Call("timer.cancel", map[string]any{"id": lookupTimer}, nil)
	_ = d.Pause()
	_ = d.SetMute(pending.wasMuted)
	pending = nil
}

// pollLookup runs once a second while a lookup waits for the device. It
// first waits for the tracks, then for the pause to hold: a pause sent while
// the device still loads the queue is lost, and unmuting then would play aloud.
func pollLookup(d Device) {
	l := pending
	if l == nil {
		return
	}
	l.tries++
	if !l.loaded {
		count, found, err := d.BrowseQueue(l.queue, 1, maxResults)
		if err == nil && count == 0 && l.tries < lookupTries {
			return
		}
		if err != nil || l.queue == albumQueue {
			endLookup()
			if l.queue == albumQueue {
				finishAlbum(d, l, found, err)
				return
			}
			_ = d.Pause()
			_ = d.SetMute(l.wasMuted)
			message("wiim: " + err.Error())
			return
		}
		l.loaded, l.found, l.tries = true, found, 0
		_ = d.Pause()
		return
	}
	if state, err := d.State(); err == nil && (state == "PLAYING" || state == "TRANSITIONING") {
		if l.tries < lookupTries {
			_ = d.Pause()
			return
		}
		// The pause never held: stop rather than unmute into playback.
		_ = d.Stop()
	}
	endLookup()
	_ = d.SetMute(l.wasMuted)
	if len(l.found) == 0 {
		message(fmt.Sprintf("WiiM: no results for %q", l.query))
		openSearch(l.query)
		return
	}
	results = l.found
	showResults(l.query)
}

func endLookup() {
	_ = cliamp.Call("timer.cancel", map[string]any{"id": lookupTimer}, nil)
	pending = nil
}

// finishAlbum jumps to the chosen track once the album queue has loaded.
func finishAlbum(d Device, l *lookup, found []Result, err error) {
	if err == nil {
		if i := indexOf(found, l.trackID); i > 1 {
			err = d.PlayQueueIndex(albumQueue, i)
		}
	}
	_ = d.SetMute(l.wasMuted)
	if err != nil {
		message("wiim: " + err.Error())
		return
	}
	message("WiiM: playing the album")
}

// onResult handles Enter on the plugin's screens.
func onResult(token, action string, index int, values map[string]string) {
	d := device()
	switch token {
	case "search":
		q := strings.TrimSpace(values["q"])
		if action == "" || q == "" {
			return
		}
		message(fmt.Sprintf("WiiM: searching for %q", q))
		if err := startLookup(d, &lookup{queue: searchQueue, query: q}, searchContext(q)); err != nil {
			message("wiim: " + err.Error())
		}
	case "results":
		if action == "New search" {
			openSearch("")
			return
		}
		if action == "" || index < 0 || index >= len(results) {
			return
		}
		playResult(d, action, index)
	}
}

func playResult(d Device, action string, index int) {
	r := results[index]
	var err error
	switch action {
	case "Play track", "Play from here":
		picked := results[index : index+1]
		if action == "Play from here" {
			picked = results[index:]
		}
		run := Run{Kind: Qobuz}
		for _, p := range picked {
			run.Tracks = append(run.Tracks, p.Track())
			run.Values = append(run.Values, p.ID)
		}
		stopFollowing()
		err = d.PlayQobuz(run)
		if err == nil {
			message(fmt.Sprintf("WiiM: playing %s", r.Title))
		}
	case "Play album":
		if r.AlbumID == "" {
			err = fmt.Errorf("no album for %s", r.Title)
			break
		}
		err = startLookup(d, &lookup{queue: albumQueue, trackID: r.ID}, albumContext(r.AlbumID))
	}
	if err != nil {
		message("wiim: " + err.Error())
	}
}
