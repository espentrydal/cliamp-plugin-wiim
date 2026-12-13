package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func ids(es []Entry) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func TestAlbumRest(t *testing.T) {
	album := []Entry{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}}
	for id, want := range map[string][]string{
		"1": {"2", "3", "4"},
		"3": {"4", "1", "2"},
		"4": {"1", "2", "3"},
		"9": {},
	} {
		if got := ids(AlbumRest(album, id)); !reflect.DeepEqual(got, want) {
			t.Errorf("AlbumRest(%s) = %v, want %v", id, got, want)
		}
	}
}

func TestSearchAndAlbums(t *testing.T) {
	var l Library
	l.SetSearch([]Result{{ID: "a", Title: "So What", AlbumID: "kob"}, {ID: "b"}})
	if e, ok := l.Entry("a"); !ok || e.AlbumID != "kob" {
		t.Fatalf("entry a = %+v %v", e, ok)
	}
	if !l.TakeSearch("a") || l.TakeSearch("a") || l.TakeSearch("zz") {
		t.Error("TakeSearch must report a search track once")
	}
	if _, ok := l.Album("kob"); ok {
		t.Error("unknown album reported")
	}
	l.SetAlbum("kob", []Result{{ID: "a"}, {ID: "c"}})
	if got, _ := l.Album("kob"); !reflect.DeepEqual(ids(got), []string{"a", "c"}) {
		t.Errorf("album = %v", ids(got))
	}
}

func TestPlayedRanking(t *testing.T) {
	var l Library
	l.Learn([]Result{{ID: "a", Title: "A", Album: "X", AlbumID: "x"}, {ID: "b", Title: "B", Album: "Y", AlbumID: "y"}})
	l.Played(Entry{ID: "a"}, 10)
	l.Played(Entry{ID: "b"}, 20)
	l.Played(Entry{ID: "b"}, 30)
	l.Played(Entry{ID: "c", Title: "C"}, 40) // unknown track: event data is kept
	if got := ids(l.MostPlayed()); !reflect.DeepEqual(got, []string{"b", "c", "a"}) {
		t.Errorf("most played = %v", got)
	}
	if got, _ := l.Tracks(mostPlayedID); got[1].Title != "C" {
		t.Errorf("unknown track entry = %+v", got[1])
	}
	top := l.TopAlbums(false)
	if len(top) != 2 || top[0].ID != "y" || top[0].N != 2 || top[0].Title != "Y" {
		t.Errorf("top albums = %+v", top)
	}
	if r := l.TopAlbums(true); r[0].ID != "y" || len(r) != 2 {
		t.Errorf("recent albums = %+v", r)
	}
	l.Played(Entry{ID: "a"}, 50)
	if r := l.TopAlbums(true); r[0].ID != "x" {
		t.Errorf("recent albums after a = %+v", r)
	}
}

func TestPlaylists(t *testing.T) {
	var l Library
	l.Learn([]Result{{ID: "a", Title: "A", AlbumID: "x"}})
	if _, err := l.Create("  "); err == nil {
		t.Error("empty name accepted")
	}
	id, err := l.Create("Tonight")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add(id, Entry{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	_ = l.Add(id, Entry{ID: "b", Title: "B"})
	tr, _ := l.Tracks(id)
	if !reflect.DeepEqual(ids(tr), []string{"a", "b"}) || tr[0].AlbumID != "x" {
		t.Errorf("tracks = %+v", tr)
	}
	if err := l.Remove(id, 0); err != nil || l.Remove(id, 5) == nil {
		t.Errorf("remove: %v", err)
	}
	if err := l.Rename(id, "Later"); err != nil || l.Playlists[0].Name != "Later" {
		t.Errorf("rename: %v", err)
	}
	if err := l.Save(id, []Entry{{ID: "z"}}); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{l.Add(mostPlayedID, Entry{ID: "a"}), l.Delete(mostPlayedID), l.Rename(mostPlayedID, "x")} {
		if err != errReadOnly {
			t.Errorf("Most played changed: %v", err)
		}
	}
	if err := l.Delete(id); err != nil || len(l.Playlists) != 0 {
		t.Errorf("delete: %v", err)
	}
	if id2, _ := l.Create("Again"); id2 == id {
		t.Error("playlist ID reused")
	}
}

func TestLibraryLimits(t *testing.T) {
	var l Library
	for i := range maxAlbums + 5 {
		l.SetAlbum(string(rune('A'+i%26))+string(rune('0'+i/26)), nil)
	}
	if len(l.AlbumTracks) != maxAlbums || len(l.AlbumOrder) != maxAlbums {
		t.Errorf("albums kept = %d %d", len(l.AlbumTracks), len(l.AlbumOrder))
	}
	var rs []Result
	for i := range maxKnown + 10 {
		rs = append(rs, Result{ID: string(rune(0x4e00 + i))})
	}
	l.SetSearch(rs[:3])
	l.Learn(rs)
	if len(l.Known) > maxKnown+10 {
		t.Errorf("known = %d", len(l.Known))
	}
	if _, ok := l.Known[rs[0].ID]; !ok {
		t.Error("pruned a search track")
	}
	// The library survives a JSON round trip, as in the plugin store.
	data, _ := json.Marshal(&l)
	var back Library
	if err := json.Unmarshal(data, &back); err != nil || len(back.AlbumOrder) != maxAlbums {
		t.Errorf("round trip: %v", err)
	}
}

func TestLastQueue(t *testing.T) {
	var l Library
	l.Learn([]Result{{ID: "a", Title: "A", AlbumID: "x"}})
	l.SetLastQueue([]Entry{{ID: "a"}, {ID: "b", Title: "B"}})
	got, err := l.Tracks(lastQueueID)
	if err != nil || !reflect.DeepEqual(ids(got), []string{"a", "b"}) || got[0].AlbumID != "x" {
		t.Fatalf("last queue = %+v %v", got, err)
	}
	l.SetLastQueue(nil)
	if got, _ := l.Tracks(lastQueueID); len(got) != 2 {
		t.Error("an empty queue replaced the last one")
	}
	for _, err := range []error{l.Add(lastQueueID, Entry{ID: "c"}), l.Delete(lastQueueID), l.Remove(lastQueueID, 0)} {
		if err != errReadOnly {
			t.Errorf("Last queue changed: %v", err)
		}
	}
}

func TestAlbumEntryNotPlayable(t *testing.T) {
	if k, _ := classify(providerPath + "album%2F5099749522428"); k != Unsupported {
		t.Error("an album entry must not join a Qobuz run")
	}
	if !isAlbumID("album/1") || isAlbumID("13176083") {
		t.Error("isAlbumID")
	}
}

func TestSearchAlbums(t *testing.T) {
	rs := []Result{
		{ID: "1", Album: "OK Computer", Artist: "Radiohead", AlbumID: "a"},
		{ID: "2", Album: "OK Computer", Artist: "Radiohead", AlbumID: "a"},
		{ID: "3", Album: "ok computer", Artist: "Radiohead", AlbumID: "b"}, // another edition
		{ID: "4", Album: "Kid A", Artist: "Radiohead", AlbumID: "c"},
		{ID: "5", Album: "Amnesiac", Artist: "Radiohead", AlbumID: "d"},
		{ID: "6", Album: "Single", Artist: "Radiohead"},
	}
	got := searchAlbums(rs, 2)
	if len(got) != 2 || got[0].AlbumID != "a" || got[1].AlbumID != "c" {
		t.Errorf("searchAlbums = %+v", got)
	}
}

func TestResumeFrom(t *testing.T) {
	var l Library
	if i, _, _ := l.ResumeFrom("", 0, false); i != -1 {
		t.Fatalf("empty library restores %d", i)
	}
	l.LastQueue = []Entry{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}
	l.LastIndex = 1
	l.Session = Session{Run: Run{Values: []string{"b", "c", "d"}}, RunPos: 0, Pos: 42}
	for _, tt := range []struct {
		name    string
		dev     string
		devPos  float64
		playing bool
		index   int
		pos     float64
		runPos  int
	}{
		{"no device", "", 0, false, 1, 42, -1},
		{"paused where it quit", "b", 42, false, 1, 42, -1},
		{"stopped at the quit track", "b", 0, false, 1, 42, -1},
		{"played on", "c", 17, true, 2, 17, 1},
		{"stopped further on", "d", 0, false, 3, 0, -1},
		{"other music", "x", 9, true, 1, 42, -1},
		{"a track before the quit", "a", 9, true, 1, 42, -1},
	} {
		i, pos, run := l.ResumeFrom(tt.dev, tt.devPos, tt.playing)
		if i != tt.index || pos != tt.pos || run != tt.runPos {
			t.Errorf("%s: got %d %v %d, want %d %v %d", tt.name, i, pos, run, tt.index, tt.pos, tt.runPos)
		}
	}
	l.LastIndex = 9
	if i, _, _ := l.ResumeFrom("", 0, false); i != 3 {
		t.Errorf("index past the end: %d", i)
	}
}
