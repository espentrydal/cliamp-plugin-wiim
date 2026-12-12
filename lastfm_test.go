package main

import "testing"

func TestLastfmID(t *testing.T) {
	id := lastfmID(Played{Artist: "Miles Davis", Title: "So What"})
	a, ti, ok := parseLastfmID(id)
	if !ok || a != "Miles Davis" || ti != "So What" {
		t.Errorf("round trip: %q %q %v", a, ti, ok)
	}
	if _, _, ok := parseLastfmID("96558655"); ok {
		t.Error("Qobuz ID taken as Last.fm ID")
	}
	if k, _ := classify(providerPath + "lf%3AMiles%20Davis%09So%20What"); k != Unsupported {
		t.Error("a Last.fm track must not join a Qobuz run")
	}
}

func TestParseRecent(t *testing.T) {
	body := []byte(`{"recenttracks":{"track":[
		{"name":"So What","artist":{"#text":"Miles Davis"},"album":{"#text":"Kind Of Blue"},"@attr":{"nowplaying":"true"}},
		{"name":"So what","artist":{"#text":"Miles Davis"},"album":{"#text":"Kind Of Blue"}},
		{"name":"Blue in Green","artist":{"#text":"Miles Davis"},"album":{"#text":"Kind Of Blue"}}]}}`)
	got, msg := parseRecent(body)
	if msg != "" || len(got) != 2 || got[1].Title != "Blue in Green" || got[0].Album != "Kind Of Blue" {
		t.Errorf("got %+v %q", got, msg)
	}
	if _, msg := parseRecent([]byte(`{"error":10,"message":"Invalid API key"}`)); msg != "Invalid API key" {
		t.Errorf("message %q", msg)
	}
}

func TestBestMatch(t *testing.T) {
	rs := []Result{{ID: "1", Title: "So What (Live)", Artist: "Miles Davis"}, {ID: "2", Title: "So What", Artist: "Someone"}, {ID: "3", Title: "So What", Artist: "Miles Davis"}}
	if r, _ := bestMatch(rs, "miles davis", "So What"); r.ID != "3" {
		t.Errorf("exact match: %s", r.ID)
	}
	if r, _ := bestMatch(rs[:2], "Miles Davis", "So What"); r.ID != "2" {
		t.Errorf("title match: %s", r.ID)
	}
	if r, _ := bestMatch(rs[:1], "x", "y"); r.ID != "1" {
		t.Errorf("fallback: %s", r.ID)
	}
	if _, ok := bestMatch(nil, "x", "y"); ok {
		t.Error("empty results matched")
	}
}
