package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	cliamp "github.com/espentrydal/cliamp-plugin-wiim/sdk"
)

const (
	syncTimer = "sync"
	maxLead   = 15 // seconds; a larger device position is not a start-up delay
	maxDrift  = 2  // seconds between the clocks before cliamp is moved
)

var (
	mirror Mirror
	// albums holds the albums of the last search, for the album browser.
	albums []Result
	// following is the track that the plugin moved cliamp to after the
	// device moved on by itself; its resolve must not restart the device.
	following string
	// advanced is set when the plugin asked cliamp for the next track after
	// the device stopped, so the next sync tick does not ask again.
	advanced bool
	// skipSeek drops the player.seek event of the plugin's own clock fix.
	skipSeek bool
)

type item = map[string]any

func trackItems(rs []Result) []item {
	out := make([]item, len(rs))
	for i, r := range rs {
		out[i] = item{"id": r.ID, "title": r.Title, "artist": r.Artist, "album": r.Album}
	}
	return out
}

// albumsOf lists each album of the results once, in result order.
func albumsOf(rs []Result) []Result {
	seen := map[string]bool{}
	var out []Result
	for _, r := range rs {
		if r.AlbumID != "" && !seen[r.AlbumID] {
			seen[r.AlbumID] = true
			out = append(out, r)
		}
	}
	return out
}

// resumePoint describes what the device plays for cliamp, so a lookup can
// put it back.
func resumePoint() *Resume {
	if !mirror.Active() {
		return nil
	}
	return &Resume{Context: queueContext(mirror.Run), Queue: queueName, Index: mirror.Pos + 1, ID: mirror.IDs[mirror.Pos], Paused: mirror.Paused, Clock: playerClock}
}

// playerClock returns cliamp's position in the current track.
func playerClock() float64 {
	var p struct {
		Position float64 `json:"position"`
	}
	_ = cliamp.Call("player.get", map[string]any{}, &p)
	return p.Position
}

// seekPlayerTo moves cliamp's clock to pos. The host's player.seek takes an
// offset from the current position, not a position.
func seekPlayerTo(pos float64) {
	skipSeek = true
	_ = cliamp.Call("player.seek", map[string]any{"seconds": pos - playerClock()}, nil)
}

// handleProvider serves the provider methods and the playback events.
func handleProvider(method string, params json.RawMessage) (any, bool, error) {
	switch method {
	case "provider.playlists":
		if user, key := lastfmConfig(); user != "" && key != "" {
			return []item{{"id": lastfmPlaylist, "name": "Recently played (Last.fm)"}}, true, nil
		}
		return []item{}, true, nil
	case "provider.tracks":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ID != lastfmPlaylist {
			return []item{}, true, nil
		}
		played, err := recentTracks()
		if err != nil {
			return nil, true, err
		}
		out := make([]item, len(played))
		for i, t := range played {
			out[i] = item{"id": lastfmID(t), "title": t.Title, "artist": t.Artist, "album": t.Album}
		}
		return out, true, nil
	case "provider.search":
		var p struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(params, &p)
		q := strings.TrimSpace(p.Query)
		if q == "" {
			return []item{}, true, nil
		}
		found, err := device().Lookup(searchQueue, searchContext(q), resumePoint())
		if err != nil {
			return nil, true, err
		}
		albums = albumsOf(found)
		return trackItems(found), true, nil
	case "provider.albums":
		out := make([]item, len(albums))
		for i, a := range albums {
			out[i] = item{"ID": a.AlbumID, "Name": a.Album, "Artist": a.Artist}
		}
		return out, true, nil
	case "provider.album_tracks":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ID == "" {
			return nil, true, errors.New("wiim: missing album id")
		}
		found, err := device().Lookup(albumQueue, albumContext(p.ID), resumePoint())
		if err != nil {
			return nil, true, err
		}
		return trackItems(found), true, nil
	case "provider.resolve":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ID == "" {
			return nil, true, errors.New("wiim: missing track id")
		}
		secs, err := startOnDevice(p.ID)
		if err != nil {
			return nil, true, err
		}
		return item{"stream": streamToken(secs, p.ID), "size": silenceSize(secs)}, true, nil
	case "provider.read":
		var p struct {
			Stream string `json:"stream"`
			Offset int64  `json:"offset"`
			Limit  int64  `json:"limit"`
		}
		_ = json.Unmarshal(params, &p)
		return silence(tokenSize(p.Stream), p.Offset, p.Limit), true, nil
	case "provider.close":
		return nil, true, nil
	case "track.change":
		var t Track
		_ = json.Unmarshal(params, &t)
		onTrackChange(t)
		return nil, true, nil
	case "playback.state":
		var p struct {
			Status string `json:"status"`
			Path   string `json:"path"`
		}
		_ = json.Unmarshal(params, &p)
		onPlaybackState(p.Status, p.Path)
		return nil, true, nil
	case "player.seek":
		var p struct {
			Position float64 `json:"position"`
		}
		_ = json.Unmarshal(params, &p)
		if skipSeek {
			skipSeek = false
		} else if mirror.Active() {
			if err := device().Seek(p.Position); err != nil {
				message("wiim: seek: " + err.Error())
			}
		}
		return nil, true, nil
	case "playback.stop", "app.quit":
		if mirror.Active() {
			_ = device().Pause()
			endMirror()
		}
		return nil, true, nil
	}
	return nil, false, nil
}

// startOnDevice makes the device play a WiiM track that cliamp is about to
// start, and returns the length of the silent stream for it.
func startOnDevice(id string) (int, error) {
	d := device()
	if artist, title, ok := parseLastfmID(id); ok {
		return startByName(d, artist, title)
	}
	followed := following == id
	following, advanced = "", false
	index, replace := mirror.OnTrack(id)
	var err error
	switch {
	case replace:
		err = startMirror(d, id)
	case index > 0:
		err = d.PlayQueueIndex(queueName, index)
	case !followed:
		// cliamp starts the same track again: start it over.
		err = d.Seek(0)
	}
	if err != nil {
		return 0, err
	}
	mirror.Paused = false
	return trackLength(d, id), nil
}

// trackLength waits until the device plays the track and returns the length
// of its silent stream. Before that, GetPositionInfo can still describe the
// queue that played before.
func trackLength(d Device, id string) int {
	for range 2 * lookupTries {
		d.Sleep(500 * time.Millisecond)
		if s, err := d.State(); err != nil || s != "PLAYING" {
			continue
		}
		if dev, _, dur, err := d.Where(); err == nil && dev == id && dur > 0 {
			return int(dur) + silencePad
		}
	}
	return fallbackSecs
}

// startByName finds a track known by name through the device search and
// plays the best match on its own: the next name is matched when cliamp
// starts it.
func startByName(d Device, artist, title string) (int, error) {
	following, advanced = "", false
	found, err := d.Lookup(searchQueue, searchContext(artist+" "+title), nil)
	if err != nil {
		return 0, err
	}
	r, ok := bestMatch(found, artist, title)
	if !ok {
		return 0, fmt.Errorf("wiim: %s - %s not found on Qobuz", artist, title)
	}
	t := r.Track()
	t.Path = providerPath + r.ID
	run := Run{Kind: Qobuz, Tracks: []Track{t}, Values: []string{r.ID}}
	stopFollowing()
	if err := d.PlayQobuz(run); err != nil {
		return 0, err
	}
	mirror = Mirror{Run: run, IDs: run.Values}
	if err := cliamp.Call("timer.every", map[string]any{"id": syncTimer, "seconds": 1}, nil); err != nil {
		return 0, err
	}
	return trackLength(d, r.ID), nil
}

// lastfmConfig returns the Last.fm user and API key, when both are set.
func lastfmConfig() (user, key string) {
	var cfg map[string]string
	_ = cliamp.Call("config", map[string]any{}, &cfg)
	_ = cliamp.Call("credentials.get", map[string]any{"key": "lastfm_key"}, &key)
	return strings.TrimSpace(cfg["lastfm_user"]), strings.TrimSpace(key)
}

// recentTracks reads the user's recently played tracks from Last.fm.
func recentTracks() ([]Played, error) {
	user, key := lastfmConfig()
	if user == "" || key == "" {
		return nil, errors.New("wiim: set lastfm_user and lastfm_key with cliamp setup plugins.wiim")
	}
	var r struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	if err := cliamp.Call("http.get", map[string]any{"url": recentURL(user, key)}, &r); err != nil {
		return nil, err
	}
	played, msg := parseRecent([]byte(r.Body))
	if r.Status != 200 || msg != "" {
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", r.Status)
		}
		return nil, errors.New("wiim: Last.fm: " + msg)
	}
	return played, nil
}

// startMirror sends the run of WiiM tracks from id on to the device.
func startMirror(d Device, id string) error {
	var tracks []Track
	if err := cliamp.Call("queue.list", map[string]any{}, &tracks); err != nil {
		return err
	}
	var q struct {
		Index int `json:"index"`
	}
	_ = cliamp.Call("queue.get", map[string]any{}, &q)
	start := -1
	for i, t := range tracks {
		if v, ok := providerID(t.Path); ok && v == id && (start < 0 || i == q.Index) {
			start = i
		}
	}
	if start < 0 {
		tracks, start = []Track{{Path: providerPath + id}}, 0
	}
	r, err := plan(tracks, start)
	if err != nil {
		return err
	}
	stopFollowing()
	if err := d.PlayQobuz(r); err != nil {
		return err
	}
	mirror = Mirror{Run: r, IDs: r.Values}
	return cliamp.Call("timer.every", map[string]any{"id": syncTimer, "seconds": 1}, nil)
}

// onTrackChange lines cliamp's clock up with the device, or releases the
// device when cliamp moves to a track that is not a WiiM track.
func onTrackChange(t Track) {
	if _, ok := providerID(t.Path); !ok {
		if mirror.Active() {
			_ = device().Pause()
			endMirror()
		}
		return
	}
	// While it loads, the device reports stale positions: trust only a small
	// lead of a playing device, which is the start-up delay.
	d := device()
	if s, err := d.State(); err != nil || s != "PLAYING" {
		return
	}
	if _, pos, _, err := d.Where(); err == nil && pos > 1.5 && pos < maxLead {
		seekPlayerTo(pos)
	}
}

func endMirror() {
	mirror = Mirror{}
	_ = cliamp.Call("timer.cancel", map[string]any{"id": syncTimer}, nil)
}

// onPlaybackState repeats pause and resume on the device.
func onPlaybackState(status, path string) {
	if !mirror.Active() {
		return
	}
	if _, ok := providerID(path); !ok {
		return
	}
	paused := status == "paused"
	if paused == mirror.Paused {
		return
	}
	mirror.Paused = paused
	d := device()
	var err error
	if paused {
		err = d.Pause()
	} else {
		err = d.Play()
	}
	if err != nil {
		message("wiim: " + err.Error())
	}
}

// syncDevice runs every second while the device follows cliamp. It moves
// cliamp on when the device has moved to the next track, and lines cliamp's
// clock up with the device when the two drift apart.
func syncDevice() {
	if !mirror.Active() {
		return
	}
	d := device()
	id, pos, _, err := d.Where()
	if err != nil {
		return
	}
	if mirror.OnDevice(id) {
		following = id
		_ = cliamp.Call("player.next", map[string]any{}, nil)
		return
	}
	if mirror.Paused {
		return
	}
	state, err := d.State()
	if err != nil {
		return
	}
	// The device stops at the end of the run it holds. When cliamp has more
	// tracks, move on now instead of after the silent padding.
	if !advanced && state == "STOPPED" && mirror.Pos == len(mirror.IDs)-1 {
		var q struct {
			HasNext bool `json:"has_next"`
		}
		if cliamp.Call("queue.get", map[string]any{}, &q) == nil && q.HasNext {
			advanced = true
			_ = cliamp.Call("player.next", map[string]any{}, nil)
		}
		return
	}
	if state == "PLAYING" && id == mirror.IDs[mirror.Pos] && pos > 0 {
		if c := playerClock(); c-pos > maxDrift || pos-c > maxDrift {
			seekPlayerTo(pos)
		}
	}
}
