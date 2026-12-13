package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The library is what the plugin keeps between runs, in cliamp's plugin
// store: the user's WiiM playlists, play counts, and the tracks and albums
// that device lookups returned, so a known album needs no new lookup.

// Entry is one WiiM track.
type Entry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Artist  string `json:"artist,omitempty"`
	Album   string `json:"album,omitempty"`
	AlbumID string `json:"album_id,omitempty"`
	Cover   string `json:"cover,omitempty"`
}

func entryOf(r Result) Entry {
	return Entry{ID: r.ID, Title: r.Title, Artist: r.Artist, Album: r.Album, AlbumID: r.AlbumID, Cover: r.Cover}
}

// Playlist is a WiiM playlist that the user made in cliamp.
type Playlist struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Tracks []Entry `json:"tracks"`
}

// Count is how often the user played a track or an album.
type Count struct {
	Entry
	N    int   `json:"n"`
	Last int64 `json:"last"` // Unix time of the last play
}

const (
	albumPrefix  = "album/" // provider ID prefix of an album entry in search results
	mostPlayedID = "most-played"
	mostPlayed   = "Most played"
	lastQueueID  = "last-queue"
	lastQueue    = "Last queue"
	maxKnown     = 1500 // tracks kept for lookups, besides those in use
	maxAlbums    = 150  // album track lists kept
	maxPlays     = 1000 // tracks with a play count
	maxTop       = 100  // entries in the most played lists
)

// searchAlbums lists the albums of search results for album entries: each
// album once, editions with the same title and artist once, at most n.
func searchAlbums(rs []Result, n int) []Result {
	seen := map[string]bool{}
	var out []Result
	for _, r := range rs {
		k := strings.ToLower(r.Album + "\t" + r.Artist)
		if r.AlbumID == "" || seen[r.AlbumID] || seen[k] || len(out) == n {
			continue
		}
		seen[r.AlbumID], seen[k] = true, true
		out = append(out, r)
	}
	return out
}

func isAlbumID(id string) bool { return strings.HasPrefix(id, albumPrefix) }

var errReadOnly = errors.New("wiim: Most played and Last queue fill themselves")

// Library is the plugin's stored state.
type Library struct {
	Playlists []Playlist        `json:"playlists"`
	Plays     map[string]*Count `json:"plays"`
	Albums    map[string]*Count `json:"albums"` // keyed by album ID; Entry.ID is the album ID
	Known     map[string]Entry  `json:"known"`
	// AlbumTracks holds the track IDs of each album in album order, and
	// AlbumOrder the album IDs from oldest to newest.
	AlbumTracks map[string][]string `json:"album_tracks"`
	AlbumOrder  []string            `json:"album_order"`
	// Search holds the track IDs of the last search that have not started
	// yet. Starting one of them on its own queues the rest of its album.
	Search []string `json:"search"`
	// LastQueue holds the WiiM tracks of cliamp's queue when it last quit.
	LastQueue []Entry `json:"last_queue"`
	// LastIndex is the track of LastQueue that played at the quit.
	LastIndex int `json:"last_index"`
	// Session is what the device held for cliamp at the quit.
	Session Session `json:"session"`
	NextID  int     `json:"next_id"`
}

func (l *Library) init() {
	if l.Plays == nil {
		l.Plays = map[string]*Count{}
	}
	if l.Albums == nil {
		l.Albums = map[string]*Count{}
	}
	if l.Known == nil {
		l.Known = map[string]Entry{}
	}
	if l.AlbumTracks == nil {
		l.AlbumTracks = map[string][]string{}
	}
}

// Learn remembers the tracks that a lookup returned.
func (l *Library) Learn(rs []Result) {
	l.init()
	for _, r := range rs {
		if r.ID != "" {
			l.Known[r.ID] = entryOf(r)
		}
	}
	l.prune()
}

// Entry returns what the library knows about a track.
func (l *Library) Entry(id string) (Entry, bool) {
	l.init()
	e, ok := l.Known[id]
	if ok {
		return e, true
	}
	if c, ok := l.Plays[id]; ok {
		return c.Entry, true
	}
	return Entry{ID: id}, false
}

// SetSearch records the tracks of a new search.
func (l *Library) SetSearch(rs []Result) {
	l.Learn(rs)
	l.Search = l.Search[:0]
	for _, r := range rs {
		l.Search = append(l.Search, r.ID)
	}
}

// TakeSearch reports whether id came from the last search and was not
// started yet, and forgets it.
func (l *Library) TakeSearch(id string) bool {
	i := slices.Index(l.Search, id)
	if i < 0 {
		return false
	}
	l.Search = slices.Delete(l.Search, i, i+1)
	return true
}

// SetAlbum remembers the tracks of an album in album order.
func (l *Library) SetAlbum(albumID string, rs []Result) {
	l.Learn(rs)
	ids := make([]string, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	l.AlbumTracks[albumID] = ids
	l.AlbumOrder = append(slices.DeleteFunc(l.AlbumOrder, func(v string) bool { return v == albumID }), albumID)
	for len(l.AlbumOrder) > maxAlbums {
		delete(l.AlbumTracks, l.AlbumOrder[0])
		l.AlbumOrder = l.AlbumOrder[1:]
	}
	l.prune()
}

// Album returns the remembered tracks of an album.
func (l *Library) Album(albumID string) ([]Entry, bool) {
	l.init()
	ids, ok := l.AlbumTracks[albumID]
	if !ok {
		return nil, false
	}
	out := make([]Entry, 0, len(ids))
	for _, id := range ids {
		e, _ := l.Entry(id)
		out = append(out, e)
	}
	return out, true
}

// AlbumRest returns the other tracks of id's album: first the ones after it,
// then the ones before it, each in album order.
func AlbumRest(album []Entry, id string) []Entry {
	i := slices.IndexFunc(album, func(e Entry) bool { return e.ID == id })
	if i < 0 {
		return nil
	}
	return append(slices.Clone(album[i+1:]), album[:i]...)
}

// Played counts a play of a track and of its album.
func (l *Library) Played(e Entry, now int64) {
	l.init()
	if known, ok := l.Entry(e.ID); ok {
		e = known
	}
	c := l.Plays[e.ID]
	if c == nil {
		c = &Count{}
		l.Plays[e.ID] = c
	}
	c.Entry, c.N, c.Last = e, c.N+1, now
	if e.AlbumID != "" {
		a := l.Albums[e.AlbumID]
		if a == nil {
			a = &Count{}
			l.Albums[e.AlbumID] = a
		}
		a.Entry = Entry{ID: e.AlbumID, Title: e.Album, Artist: e.Artist, Cover: e.Cover}
		a.N, a.Last = a.N+1, now
	}
	trim(l.Plays, maxPlays)
	trim(l.Albums, maxPlays)
}

// ranked sorts counts by plays, then by the last play, newest first.
func ranked(m map[string]*Count, n int) []Count { return sorted(m, n, false) }

// sorted sorts counts by plays, or by the last play when recent is set.
func sorted(m map[string]*Count, n int, recent bool) []Count {
	out := make([]Count, 0, len(m))
	for _, c := range m {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Count) int {
		if recent && a.Last != b.Last {
			return int(b.Last - a.Last)
		}
		if a.N != b.N {
			return b.N - a.N
		}
		if a.Last != b.Last {
			return int(b.Last - a.Last)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out[:min(n, len(out))]
}

// trim drops the least played entries above n.
func trim(m map[string]*Count, n int) {
	if len(m) <= n {
		return
	}
	for _, c := range ranked(m, len(m))[n:] {
		delete(m, c.ID)
	}
}

// MostPlayed lists the most played tracks.
func (l *Library) MostPlayed() []Entry {
	var out []Entry
	for _, c := range ranked(l.Plays, maxTop) {
		out = append(out, c.Entry)
	}
	return out
}

// TopAlbums lists the most played albums, or the last played with recent.
func (l *Library) TopAlbums(recent bool) []Count { return sorted(l.Albums, maxTop, recent) }

// prune forgets known tracks that nothing uses once there are too many.
func (l *Library) prune() {
	if len(l.Known) <= maxKnown {
		return
	}
	used := map[string]bool{}
	for _, id := range l.Search {
		used[id] = true
	}
	for _, ids := range l.AlbumTracks {
		for _, id := range ids {
			used[id] = true
		}
	}
	for id := range l.Known {
		if !used[id] {
			delete(l.Known, id)
		}
	}
}

// SetLastQueue keeps the WiiM tracks of the queue that cliamp had when it
// quit. An empty queue keeps the one before, so a quit with nothing queued
// does not lose it.
func (l *Library) SetLastQueue(es []Entry) {
	if len(es) == 0 {
		return
	}
	for i, e := range es {
		if known, ok := l.Entry(e.ID); ok {
			es[i] = known
		}
	}
	l.LastQueue = es
}

// Session is where the device stood for cliamp when cliamp quit, so the next
// start can go on from there.
type Session struct {
	Run    Run     `json:"run"`     // the run that the device holds
	RunPos int     `json:"run_pos"` // the index in Run.Values that it played
	Pos    float64 `json:"pos"`     // seconds into that track
}

// ResumeFrom decides where the next start goes on. dev is the track that the
// device reports and devPos its position; playing tells whether it still
// plays. It returns the index in LastQueue to restore from, the position in
// that track, and the index in Session.Run that the device plays, or -1 when
// cliamp must not follow the device. index is -1 when there is nothing to
// restore.
func (l *Library) ResumeFrom(dev string, devPos float64, playing bool) (index int, pos float64, runPos int) {
	if len(l.LastQueue) == 0 {
		return -1, 0, -1
	}
	s := l.Session
	index, pos, runPos = min(max(l.LastIndex, 0), len(l.LastQueue)-1), s.Pos, -1
	if dev == "" {
		return index, pos, runPos
	}
	// The device went on through its run after the quit, so its track is
	// at or after the one that played then.
	for k := max(s.RunPos, 0); k < len(s.Run.Values); k++ {
		if s.Run.Values[k] != dev {
			continue
		}
		at := -1
		if i := index + k - s.RunPos; i < len(l.LastQueue) && l.LastQueue[i].ID == dev {
			at = i
		} else {
			for i := index; i < len(l.LastQueue); i++ {
				if l.LastQueue[i].ID == dev {
					at = i
					break
				}
			}
		}
		if at < 0 {
			break
		}
		index = at
		if playing || devPos > 0 || k != s.RunPos {
			pos = devPos
		}
		if playing {
			runPos = k
		}
		break
	}
	return index, pos, runPos
}

func (l *Library) playlist(id string) (*Playlist, error) {
	if id == mostPlayedID || id == lastQueueID {
		return nil, errReadOnly
	}
	for i := range l.Playlists {
		if l.Playlists[i].ID == id {
			return &l.Playlists[i], nil
		}
	}
	return nil, fmt.Errorf("wiim: no playlist %q", id)
}

// Create makes an empty playlist and returns its ID.
func (l *Library) Create(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("wiim: the playlist needs a name")
	}
	l.NextID++
	id := fmt.Sprintf("pl-%d", l.NextID)
	l.Playlists = append(l.Playlists, Playlist{ID: id, Name: name})
	return id, nil
}

// Add appends a track to a playlist.
func (l *Library) Add(id string, e Entry) error {
	p, err := l.playlist(id)
	if err != nil {
		return err
	}
	if known, ok := l.Entry(e.ID); ok {
		e = known
	}
	p.Tracks = append(p.Tracks, e)
	return nil
}

// Remove drops the track at index from a playlist.
func (l *Library) Remove(id string, index int) error {
	p, err := l.playlist(id)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(p.Tracks) {
		return fmt.Errorf("wiim: no track %d in %q", index, p.Name)
	}
	p.Tracks = slices.Delete(p.Tracks, index, index+1)
	return nil
}

// Save replaces the tracks of a playlist.
func (l *Library) Save(id string, tracks []Entry) error {
	p, err := l.playlist(id)
	if err != nil {
		return err
	}
	p.Tracks = tracks
	return nil
}

// Rename gives a playlist a new name.
func (l *Library) Rename(id, name string) error {
	p, err := l.playlist(id)
	if err != nil {
		return err
	}
	if name = strings.TrimSpace(name); name == "" {
		return errors.New("wiim: the playlist needs a name")
	}
	p.Name = name
	return nil
}

// Delete removes a playlist.
func (l *Library) Delete(id string) error {
	if _, err := l.playlist(id); err != nil {
		return err
	}
	l.Playlists = slices.DeleteFunc(l.Playlists, func(p Playlist) bool { return p.ID == id })
	return nil
}

// Tracks returns the tracks of a playlist, Most played included.
func (l *Library) Tracks(id string) ([]Entry, error) {
	switch id {
	case mostPlayedID:
		return l.MostPlayed(), nil
	case lastQueueID:
		return l.LastQueue, nil
	}
	p, err := l.playlist(id)
	if err != nil {
		return nil, err
	}
	return p.Tracks, nil
}
