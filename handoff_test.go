package main

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		path  string
		kind  Kind
		value string
	}{
		{"plugin://qobuz/364747539", Qobuz, "364747539"},
		{"qobuz://track/424244668", Qobuz, "424244668"},
		{"plugin://qobuz/a%2Fb", Qobuz, "a/b"},
		{"plugin://qobuz/", Unsupported, ""},
		{"https://example.org/stream.mp3", URL, "https://example.org/stream.mp3"},
		{"http://192.0.2.5:4533/rest/stream?id=1", URL, "http://192.0.2.5:4533/rest/stream?id=1"},
		{"/home/user/Music/a.flac", Unsupported, ""},
		{"spotify:track:1", Unsupported, ""},
	}
	for _, tc := range tests {
		k, v := classify(tc.path)
		if k != tc.kind || v != tc.value {
			t.Errorf("classify(%q) = %v %q, want %v %q", tc.path, k, v, tc.kind, tc.value)
		}
	}
}

func TestPlanTakesRunOfSameKind(t *testing.T) {
	q := []Track{
		{Path: "/local.flac"},
		{Path: "plugin://qobuz/1", Title: "A"},
		{Path: "plugin://qobuz/2", Title: "B"},
		{Path: "https://example.org/x.mp3"},
		{Path: "plugin://qobuz/3"},
	}
	r, err := plan(q, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != Qobuz || strings.Join(r.Values, ",") != "1,2" {
		t.Errorf("plan = %v %v", r.Kind, r.Values)
	}
	if _, err := plan(q, 0); err == nil {
		t.Error("want error for a local file")
	}
	if _, err := plan(nil, 0); err == nil {
		t.Error("want error for an empty queue")
	}
}

func TestPlanCapsQueue(t *testing.T) {
	q := make([]Track, maxQueue+10)
	for i := range q {
		q[i].Path = "plugin://qobuz/1"
	}
	r, _ := plan(q, 0)
	if len(r.Tracks) != maxQueue {
		t.Errorf("len = %d", len(r.Tracks))
	}
}

func TestQueueContextEscapesMetadata(t *testing.T) {
	r := Run{Kind: Qobuz, Tracks: []Track{{Title: "Rock & Roll", Artist: "A<B"}}, Values: []string{"42"}}
	got := queueContext(r)
	for _, want := range []string{
		"<ListName>cliamp</ListName>", "<SourceName>Qobuz</SourceName>", "<TrackNumber>1</TrackNumber>",
		"<Track1><Id>42</Id>", "<Source>Qobuz</Source></Track1>",
		"Rock &amp;amp; Roll", // title escaped in DIDL, then DIDL escaped inside Metadata
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "A<B") {
		t.Error("artist not escaped")
	}
}

func TestURLSessionArmsEachNextOnce(t *testing.T) {
	s := &URLSession{Run: Run{Values: []string{"u0", "u1", "u2"}}}
	next, ok := s.Advance("u0")
	if !ok || next != 1 {
		t.Fatalf("first = %d %v", next, ok)
	}
	s.Armed = next
	if _, ok := s.Advance("u0"); ok {
		t.Error("re-armed the same track")
	}
	next, ok = s.Advance("u1")
	if !ok || next != 2 || s.Pos != 1 {
		t.Errorf("after move = %d %v pos %d", next, ok, s.Pos)
	}
	s.Armed = next
	if _, ok := s.Advance("u2"); ok || s.Pos != 2 {
		t.Errorf("last track: ok %v pos %d", ok, s.Pos)
	}
	if _, ok := s.Advance("other"); ok {
		t.Error("unknown URI should not arm")
	}
}

func TestURLSessionStep(t *testing.T) {
	s := &URLSession{Run: Run{Values: []string{"u0", "u1"}}, Armed: 1}
	if !s.Step(1) || s.Pos != 1 || s.Armed != 0 {
		t.Errorf("step next: pos %d armed %d", s.Pos, s.Armed)
	}
	if s.Step(1) {
		t.Error("stepped past the end")
	}
	if !s.Step(-1) || s.Pos != 0 {
		t.Errorf("step prev: pos %d", s.Pos)
	}
	if s.Step(-1) {
		t.Error("stepped before the start")
	}
}
