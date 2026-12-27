package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	cliamp "github.com/espentrydal/cliamp-plugin-wiim/sdk"
)

const (
	syncTimer    = "sync"
	syncInterval = 3 // seconds between device polls; keeps the single WASM worker free for reads and hooks
	maxLead   = 15 // seconds; a larger device position is not a start-up delay
	maxDrift  = 2  // seconds between the clocks before cliamp is moved

	libraryKey      = "library"
	maxSearchAlbums = 6
)

var (
	mirror Mirror
	// lib is the plugin's stored state; see library.
	lib *Library
	// following is the track that the plugin moved cliamp to after the
	// device moved on by itself; its resolve must not restart the device.
	following string
	// advanced is set when the plugin asked cliamp for the next track after
	// the device stopped, so the next sync tick does not ask again.
	advanced bool
	// skipSeek drops the player.seek event of the plugin's own clock fix.
	skipSeek bool
	// formatFor is the device track whose format cliamp shows. cliamp
	// clears the format when a track starts, so a new track sends it again.
	formatFor string
	// resumeAt is the track and position where the restored queue goes on.
	// The next start of that track moves the device there.
	resumeAt struct {
		ID  string
		Pos float64
	}
	// lastVol tracks cliamp's volume in dB so relative +/- changes forward to the WiiM.
	lastVol float64
	haveVol bool
	// modeShuffle, modeRepeat and modeQueued mirror cliamp's playback mode.
	modeShuffle bool
	modeRepeat  string
	modeQueued  int
	speedWarned bool
)

type item = map[string]any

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
	var p struct {
		ID     string          `json:"id"`
		Name   string          `json:"name"`
		Query  string          `json:"query"`
		Index  int             `json:"index"`
		Offset int             `json:"offset"`
		Sort   string          `json:"sort"`
		Track  json.RawMessage `json:"track"`
		Tracks json.RawMessage `json:"tracks"`
	}
	if strings.HasPrefix(method, "provider.") {
		_ = json.Unmarshal(params, &p)
	}
	l := library()
	switch method {
	case "provider.playlists":
		out := []item{{"id": mostPlayedID, "name": mostPlayed, "trackCount": len(l.MostPlayed())}}
		if len(l.LastQueue) > 0 {
			out = append(out, item{"id": lastQueueID, "name": lastQueue, "trackCount": len(l.LastQueue)})
		}
		for _, pl := range l.Playlists {
			out = append(out, item{"id": pl.ID, "name": pl.Name, "trackCount": len(pl.Tracks)})
		}
		return out, true, nil
	case "provider.tracks":
		es, err := l.Tracks(p.ID)
		return entryItems(es), true, err
	case "provider.create":
		id, err := l.Create(p.Name)
		return id, true, changed(err)
	case "provider.add":
		e, err := trackEntry(p.Track)
		if err == nil {
			err = l.Add(p.ID, e)
		}
		return nil, true, changed(err)
	case "provider.save":
		var raws []json.RawMessage
		_ = json.Unmarshal(p.Tracks, &raws)
		es := make([]Entry, 0, len(raws))
		for _, raw := range raws {
			e, err := trackEntry(raw)
			if err != nil {
				return nil, true, err
			}
			es = append(es, e)
		}
		return nil, true, changed(l.Save(p.ID, es))
	case "provider.remove":
		return nil, true, changed(l.Remove(p.ID, p.Index))
	case "provider.rename":
		return nil, true, changed(l.Rename(p.ID, p.Name))
	case "provider.delete":
		return nil, true, changed(l.Delete(p.ID))
	case "provider.search":
		q := strings.TrimSpace(p.Query)
		if q == "" {
			return []item{}, true, nil
		}
		found, err := device().Lookup(searchQueue, searchContext(q), resumePoint())
		if err != nil {
			return nil, true, err
		}
		l.SetSearch(found)
		saveLibrary()
		return searchItems(found), true, nil
	case "provider.albums":
		out := []item{}
		if p.Offset > 0 {
			return out, true, nil
		}
		for _, a := range l.TopAlbums(p.Sort == "recent") {
			out = append(out, item{"ID": a.ID, "Name": a.Title, "Artist": a.Artist})
		}
		return out, true, nil
	case "provider.album_tracks":
		if p.ID == "" {
			return nil, true, errors.New("wiim: missing album id")
		}
		es, err := albumTracks(p.ID, resumePoint())
		return entryItems(es), true, err
	case "provider.resolve":
		if p.ID == "" {
			return nil, true, errors.New("wiim: missing track id")
		}
		secs, err := startOnDevice(p.ID)
		if err != nil {
			return nil, true, err
		}
		return item{"stream": streamToken(secs, p.ID), "size": silenceSize(secs)}, true, nil
	case "provider.read":
		var r struct {
			Stream string `json:"stream"`
			Offset int64  `json:"offset"`
			Limit  int64  `json:"limit"`
		}
		_ = json.Unmarshal(params, &r)
		return silence(tokenSize(r.Stream), r.Offset, r.Limit), true, nil
	case "provider.close":
		return nil, true, nil
	case "track.scrobble":
		var t Track
		_ = json.Unmarshal(params, &t)
		if id, ok := providerID(t.Path); ok && !isAlbumID(id) {
			l.Played(Entry{ID: id, Title: t.Title, Artist: t.Artist, Album: t.Album}, time.Now().Unix())
			saveLibrary()
		}
		return nil, true, nil
	case "track.change":
		var t Track
		_ = json.Unmarshal(params, &t)
		onTrackChange(t)
		return nil, true, nil
	case "playback.state":
		var s struct {
			Status string `json:"status"`
			Path   string `json:"path"`
		}
		_ = json.Unmarshal(params, &s)
		onPlaybackState(s.Status, s.Path)
		return nil, true, nil
	case "player.seek":
		var s struct {
			Position float64 `json:"position"`
		}
		_ = json.Unmarshal(params, &s)
		if skipSeek {
			skipSeek = false
		} else if mirror.Active() {
			if err := device().Seek(s.Position); err != nil {
				message("wiim: seek: " + err.Error())
			}
		}
		return nil, true, nil
	case "player.volume":
		var v struct {
			DB float64 `json:"db"`
		}
		_ = json.Unmarshal(params, &v)
		onPlayerVolume(v.DB)
		return nil, true, nil
	case "player.mode":
		var m struct {
			Shuffle bool   `json:"shuffle"`
			Repeat  string `json:"repeat"`
		}
		_ = json.Unmarshal(params, &m)
		modeShuffle, modeRepeat = m.Shuffle, m.Repeat
		return nil, true, nil
	case "queue.change":
		var q struct {
			Queued int `json:"queued"`
		}
		_ = json.Unmarshal(params, &q)
		modeQueued = q.Queued
		return nil, true, nil
	case "playback.stop", "app.quit":
		if method == "app.quit" {
			saveLastQueue()
		}
		if mirror.Active() {
			if method == "playback.stop" || !keepPlaying() {
				_ = device().Pause()
			}
			endMirror()
		}
		return nil, true, nil
	case "app.start":
		restoreQueue()
		return nil, true, nil
	}
	return nil, false, nil
}

// library loads the plugin's stored state on first use. The host may start
// a new instance after a timeout, so the store is the source of truth.
func library() *Library {
	if lib == nil {
		lib = &Library{}
		if err := cliamp.Call("store.get", map[string]any{"key": libraryKey}, lib); err != nil || lib == nil {
			lib = &Library{}
		}
		lib.init()
	}
	return lib
}

func saveLibrary() {
	if err := cliamp.Call("store.set", map[string]any{"key": libraryKey, "value": lib}, nil); err != nil {
		message("wiim: cannot save the library: " + err.Error())
	}
}

// saveLastQueue keeps the WiiM tracks of cliamp's queue, the one that plays
// and where the device stands, for the next run.
func saveLastQueue() {
	var tracks []Track
	if cliamp.Call("queue.list", map[string]any{}, &tracks) != nil {
		return
	}
	var q struct {
		Index int `json:"index"`
	}
	_ = cliamp.Call("queue.get", map[string]any{}, &q)
	var es []Entry
	current := 0
	for i, t := range tracks {
		if id, ok := providerID(t.Path); ok && !isAlbumID(id) {
			if i <= q.Index {
				current = len(es)
			}
			es = append(es, Entry{ID: id, Title: t.Title, Artist: t.Artist, Album: t.Album})
		}
	}
	if len(es) == 0 {
		return
	}
	l := library()
	l.SetLastQueue(es)
	l.LastIndex, l.Session = current, Session{}
	if mirror.Active() {
		// cliamp's player reports no position at app.quit, so the device's
		// own position is the one to keep.
		l.Session = Session{Run: mirror.Run, RunPos: mirror.Pos}
		if id, pos, _, err := device().Where(); err == nil && id == mirror.IDs[mirror.Pos] {
			l.Session.Pos = pos
		}
	}
	saveLibrary()
}

// restoreQueue puts the last queue back when cliamp starts with an empty
// queue. When the device still plays a track of it, cliamp follows that
// track without restarting it. Otherwise the restored queue starts at the
// track that played at the quit, and its next start goes on at the saved
// position.
func restoreQueue() {
	l := library()
	if len(l.LastQueue) == 0 {
		return
	}
	var queued []Track
	if cliamp.Call("queue.list", map[string]any{}, &queued) != nil || len(queued) > 0 {
		return
	}
	d := device()
	dev, devPos, playing := "", 0.0, false
	if id, pos, _, err := d.Where(); err == nil {
		dev, devPos = id, pos
		if s, err := d.State(); err == nil {
			playing = s == "PLAYING"
		}
	}
	index, pos, runPos := l.ResumeFrom(dev, devPos, playing)
	if index < 0 {
		return
	}
	for _, e := range l.LastQueue[index:] {
		_ = cliamp.Call("queue.add", map[string]any{"track": map[string]any{
			"path": providerPath + url.PathEscape(e.ID), "title": e.Title, "artist": e.Artist, "album": e.Album, "stream": true}}, nil)
	}
	if runPos >= 0 {
		mirror = Mirror{Run: l.Session.Run, IDs: l.Session.Run.Values, Pos: runPos}
		following = dev
		syncPlayerState()
		_ = cliamp.Call("queue.jump", map[string]any{"index": 0}, nil)
		_ = cliamp.Call("timer.every", map[string]any{"id": syncTimer, "seconds": syncInterval}, nil)
		return
	}
	resumeAt.ID, resumeAt.Pos = l.LastQueue[index].ID, pos
	message(fmt.Sprintf("wiim: restored the last queue; press play to go on at %d:%02d", int(pos)/60, int(pos)%60))
}

// changed saves the library after a successful playlist edit.
func changed(err error) error {
	if err == nil {
		saveLibrary()
	}
	return err
}

// trackEntry reads a WiiM track that cliamp passes to a playlist method.
func trackEntry(raw json.RawMessage) (Entry, error) {
	var t struct{ Path, Title, Artist, Album string }
	if err := json.Unmarshal(raw, &t); err != nil {
		return Entry{}, err
	}
	id, ok := providerID(t.Path)
	if !ok || isAlbumID(id) {
		return Entry{}, fmt.Errorf("wiim: %q is not a WiiM track", t.Title)
	}
	return Entry{ID: id, Title: t.Title, Artist: t.Artist, Album: t.Album}, nil
}

func entryItems(es []Entry) []item {
	out := make([]item, len(es))
	for i, e := range es {
		out[i] = item{"id": e.ID, "title": e.Title, "artist": e.Artist, "album": e.Album}
	}
	return out
}

// searchItems lists the albums of the results first, as cliamp's album
// entries, then the tracks.
func searchItems(found []Result) []item {
	var out []item
	for _, a := range searchAlbums(found, maxSearchAlbums) {
		out = append(out, item{"id": albumPrefix + a.AlbumID, "title": a.Album, "artist": a.Artist, "album": a.Album,
			"meta": map[string]string{"kind": "album", "albumID": a.AlbumID}})
	}
	for _, r := range found {
		out = append(out, item{"id": r.ID, "title": r.Title, "artist": r.Artist, "album": r.Album})
	}
	return out
}

// albumTracks returns an album's tracks, from the library when it knows the
// album, or else from a device lookup.
func albumTracks(albumID string, r *Resume) ([]Entry, error) {
	l := library()
	if es, ok := l.Album(albumID); ok {
		return es, nil
	}
	found, err := device().Lookup(albumQueue, albumContext(albumID), r)
	if err != nil {
		return nil, err
	}
	l.SetAlbum(albumID, found)
	saveLibrary()
	es, _ := l.Album(albumID)
	return es, nil
}

// startOnDevice makes the device play a WiiM track that cliamp is about to
// start, and returns the length of the silent stream for it.
func startOnDevice(id string) (int, error) {
	d := device()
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
	secs := trackLength(d, id)
	if resumeAt.ID == id && replace && resumeAt.Pos > 1 {
		seekDevice(d, id, resumeAt.Pos)
	}
	resumeAt.ID, resumeAt.Pos = "", 0
	return secs, nil
}

// trackLength waits until the device plays the track and returns the length
// of its silent stream. Before that, GetPositionInfo can still describe the
// queue that played before.
func trackLength(d Device, id string) int {
	for range lookupTries {
		d.Sleep(400 * time.Millisecond)
		dev, _, dur, err := d.Where()
		if err != nil || dev != id || dur <= 0 {
			continue
		}
		if s, err := d.State(); err == nil && s == "PLAYING" {
			return int(dur) + silencePad
		}
	}
	return fallbackSecs
}

// seekDevice moves the device to pos in track id. Just after a queue
// starts, the device can drop a seek, so the plugin checks and tries again.
func seekDevice(d Device, id string, pos float64) {
	for range 4 {
		if d.Seek(pos) == nil {
			d.Sleep(700 * time.Millisecond)
			if dev, at, _, err := d.Where(); err == nil && dev == id && at >= pos-2 {
				return
			}
		}
		d.Sleep(500 * time.Millisecond)
	}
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
	// A search result that starts on its own brings the rest of its album.
	if start == len(tracks)-1 && library().TakeSearch(id) {
		saveLibrary()
		for _, e := range albumRest(id) {
			t := Track{Path: providerPath + url.PathEscape(e.ID), Title: e.Title, Artist: e.Artist, Album: e.Album}
			_ = cliamp.Call("queue.add", map[string]any{"track": map[string]any{
				"path": t.Path, "title": t.Title, "artist": t.Artist, "album": t.Album, "stream": true}}, nil)
			tracks = append(tracks, t)
		}
	}
	syncPlayerState()
	queued := 0
	for _, t := range tracks {
		if t.Queued {
			queued++
		}
	}
	modeQueued = queued
	var (
		r   Run
		err error
	)
	if singleTrackMode() {
		r, err = plan(tracks[start:start+1], 0)
	} else {
		r, err = plan(tracks, start)
	}
	if err != nil {
		return err
	}
	stopFollowing()
	if err := d.PlayQobuz(r); err != nil {
		return err
	}
	mirror = Mirror{Run: r, IDs: r.Values}
	return cliamp.Call("timer.every", map[string]any{"id": syncTimer, "seconds": syncInterval}, nil)
}

// albumRest returns the tracks of id's album that follow it, then the ones
// before it. The lookup of an unknown album takes the device over, which is
// fine: it is about to play this album anyway.
func albumRest(id string) []Entry {
	e, _ := library().Entry(id)
	if e.AlbumID == "" {
		return nil
	}
	album, err := albumTracks(e.AlbumID, nil)
	if err != nil {
		message("wiim: cannot read the album: " + err.Error())
		return nil
	}
	return AlbumRest(album, id)
}

// onTrackChange lines cliamp's clock up with the device, or releases the
// device when cliamp moves to a track that is not a WiiM track.
func onTrackChange(t Track) {
	formatFor = ""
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

// showFormat shows in cliamp the format that the device plays. A cliamp
// without player.set_stream_format refuses the call; the plugin then keeps
// quiet until the next track.
func showFormat(d Device, id string) {
	f, err := d.Format()
	if err != nil {
		return
	}
	formatFor = id
	// The device's bit depth (format_s) is not the source's: it reported 24
	// and later 32 for the same Qobuz track, so the plugin leaves it out.
	_ = cliamp.Call("player.set_stream_format", map[string]any{"sample_rate": f.Rate, "bitrate": f.Kbps}, nil)
}

func endMirror() {
	mirror = Mirror{}
	_ = cliamp.Call("timer.cancel", map[string]any{"id": syncTimer}, nil)
}

func singleTrackMode() bool {
	return modeShuffle || modeRepeat == "One" || modeQueued > 0
}

// syncPlayerState reads cliamp's volume, speed and playback mode, and warns
// once when playback speed is not 1.0x (which breaks silent-stream clock sync).
func syncPlayerState() {
	var p struct {
		Volume  float64 `json:"volume"`
		Speed   float64 `json:"speed"`
		Shuffle bool    `json:"shuffle"`
		Repeat  string  `json:"repeat"`
	}
	if cliamp.Call("player.get", map[string]any{}, &p) != nil {
		return
	}
	lastVol, haveVol = p.Volume, true
	modeShuffle, modeRepeat = p.Shuffle, p.Repeat
	if p.Speed != 0 && math.Abs(p.Speed-1.0) > 0.01 {
		if !speedWarned {
			speedWarned = true
			message(fmt.Sprintf("wiim: playback speed is %.2fx; press [ or ] to set 1.00x", p.Speed))
		}
	} else {
		speedWarned = false
	}
}

// onPlayerVolume forwards relative cliamp +/- volume steps to the WiiM while
// mirroring, keeping the step bounded so a large jump never blasts the amp.
func onPlayerVolume(db float64) {
	if !haveVol {
		lastVol, haveVol = db, true
		return
	}
	delta := db - lastVol
	lastVol = db
	if !mirror.Active() {
		return
	}
	step := volumeDelta(delta)
	if step == 0 {
		return
	}
	d := device()
	cur, err := d.Volume()
	if err != nil {
		return
	}
	next := min(max(cur+step, 0), 100)
	if err := d.SetVolume(next); err != nil {
		message("wiim: " + err.Error())
		return
	}
	message(fmt.Sprintf("wiim: volume %d", next))
}

// onPlaybackState repeats pause and resume on the device. Even if a timeout
// restarted the module and cleared mirror, keep forwarding pause/resume for
// WiiM tracks so playback stays under cliamp's control.
func onPlaybackState(status, path string) {
	if _, ok := providerID(path); !ok {
		return
	}
	if status != "paused" && status != "playing" {
		return
	}
	paused := status == "paused"
	if mirror.Active() {
		if paused == mirror.Paused {
			return
		}
		mirror.Paused = paused
	}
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

// jumpToQueueTrack moves cliamp to a later track matching id (for example
// after the machine wakes up several tracks later).
func jumpToQueueTrack(id string) bool {
	var tracks []Track
	if cliamp.Call("queue.list", map[string]any{}, &tracks) != nil {
		return false
	}
	var q struct {
		Index int `json:"index"`
	}
	_ = cliamp.Call("queue.get", map[string]any{}, &q)
	for i := q.Index + 1; i < len(tracks); i++ {
		if v, ok := providerID(tracks[i].Path); ok && v == id {
			return cliamp.Call("queue.jump", map[string]any{"index": i}, nil) == nil
		}
	}
	return false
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
	if delta := mirror.OnDevice(id); delta > 0 {
		if modeRepeat == "One" {
			mirror.Pos -= delta
			if d.PlayQueueIndex(queueName, mirror.Pos+1) == nil {
				seekPlayerTo(0)
			}
			return
		}
		if modeShuffle || modeQueued > 0 {
			_ = cliamp.Call("player.next", map[string]any{}, nil)
			return
		}
		following = id
		if delta == 1 || !jumpToQueueTrack(id) {
			_ = cliamp.Call("player.next", map[string]any{}, nil)
		}
		return
	}
	if mirror.Paused {
		return
	}
	state, err := d.State()
	if err != nil {
		return
	}
	if state == "PLAYING" {
		advanced = false
	}
	// The device stops at the end of the run it holds. When cliamp has more
	// tracks, move on now instead of after the silent padding.
	if !advanced && state == "STOPPED" && mirror.Pos == len(mirror.IDs)-1 {
		if modeRepeat == "One" {
			advanced = true
			if d.PlayQueueIndex(queueName, mirror.Pos+1) == nil {
				seekPlayerTo(0)
			}
			return
		}
		var q struct {
			HasNext bool `json:"has_next"`
		}
		if cliamp.Call("queue.get", map[string]any{}, &q) == nil && q.HasNext {
			advanced = true
			_ = cliamp.Call("player.next", map[string]any{}, nil)
		}
		return
	}
	if state == "PLAYING" && id == mirror.IDs[mirror.Pos] && id != formatFor {
		showFormat(d, id)
	}
	if state == "PLAYING" && id == mirror.IDs[mirror.Pos] && pos > 0 {
		if c := playerClock(); c-pos > maxDrift || pos-c > maxDrift {
			seekPlayerTo(pos)
		}
	}
}
