package main

import (
	"bytes"
	"testing"
)

func TestSilence(t *testing.T) {
	size := silenceSize(2)
	if size != 44+2*silenceRate {
		t.Fatalf("size %d", size)
	}
	h := silence(size, 0, 64)
	if string(h[0:4]) != "RIFF" || string(h[8:16]) != "WAVEfmt " || string(h[36:40]) != "data" {
		t.Fatalf("bad header % x", h[:44])
	}
	if !bytes.Equal(h[44:], bytes.Repeat([]byte{0x80}, 20)) {
		t.Errorf("samples after header: % x", h[44:])
	}
	if got := silence(size, 10, 4); !bytes.Equal(got, wavHeader(size)[10:14]) {
		t.Errorf("header slice: % x", got)
	}
	if got := silence(size, size-3, 10); len(got) != 3 {
		t.Errorf("tail length %d", len(got))
	}
	if silence(size, size, 10) != nil {
		t.Error("read past end")
	}
	if got := tokenSize(streamToken(2, "96558653")); got != size {
		t.Errorf("tokenSize = %d", got)
	}
	if tokenSize("other") != 0 {
		t.Error("bad token accepted")
	}
}

func TestClockSecs(t *testing.T) {
	for in, want := range map[string]float64{"0:09:07": 547, "1:00:00.5": 3600.5, "": 0, "NOT_IMPLEMENTED": 0} {
		if got := clockSecs(in); got != want {
			t.Errorf("clockSecs(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestProviderIDs(t *testing.T) {
	if id, ok := providerID("plugin://wiim/123"); !ok || id != "123" {
		t.Errorf("providerID = %q %v", id, ok)
	}
	if _, ok := providerID("plugin://qobuz/123"); ok {
		t.Error("other provider accepted")
	}
	if k, v := classify("plugin://wiim/42"); k != Qobuz || v != "42" {
		t.Errorf("classify = %v %q", k, v)
	}
	if id := deviceTrackID("https://example.org/file?uid=1&eid=96558655&fmt=6"); id != "96558655" {
		t.Errorf("deviceTrackID = %q", id)
	}
}

func TestMirror(t *testing.T) {
	var m Mirror
	if _, replace := m.OnTrack("a"); !replace {
		t.Fatal("inactive mirror must send a queue")
	}
	m = Mirror{IDs: []string{"a", "b", "c"}}
	if i, replace := m.OnTrack("a"); i != 0 || replace {
		t.Errorf("same track: %d %v", i, replace)
	}
	if i, replace := m.OnTrack("c"); i != 3 || replace || m.Pos != 2 {
		t.Errorf("skip ahead: %d %v pos %d", i, replace, m.Pos)
	}
	if i, replace := m.OnTrack("a"); i != 1 || replace || m.Pos != 0 {
		t.Errorf("going back must jump in place: %d %v pos %d", i, replace, m.Pos)
	}
	if _, replace := m.OnTrack("z"); !replace {
		t.Error("unknown track must send a new queue")
	}
	m = Mirror{IDs: []string{"a", "b", "c", "d"}}
	if m.OnDevice("a") != 0 || m.OnDevice("b") != 1 || m.Pos != 1 {
		t.Errorf("OnDevice next: pos %d", m.Pos)
	}
	if i, replace := m.OnTrack("b"); i != 0 || replace {
		t.Error("the echo of player.next must do nothing")
	}
	if delta := m.OnDevice("d"); delta != 2 || m.Pos != 3 {
		t.Errorf("OnDevice multi-track catch-up: delta %d pos %d", delta, m.Pos)
	}
}

func TestVolumeDelta(t *testing.T) {
	for in, want := range map[float64]int{1: 3, -1: -3, 0: 0, 20: 15, -20: -15} {
		if got := volumeDelta(in); got != want {
			t.Errorf("volumeDelta(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestFormatStatusLine(t *testing.T) {
	got := formatStatusLine(Status{
		State: "PLAYING", Volume: 42, Title: "Track", Artist: "Band", Position: "0:01:02", Duration: "0:03:04",
	})
	want := "wiim: playing · vol 42 · Band - Track (0:01:02/0:03:04)"
	if got != want {
		t.Errorf("formatStatusLine = %q, want %q", got, want)
	}
}

func TestRelTime(t *testing.T) {
	for in, want := range map[float64]string{0: "0:00:00", 61.4: "0:01:01", 3725: "1:02:05", -3: "0:00:00"} {
		if got := relTime(in); got != want {
			t.Errorf("relTime(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestParseFormat(t *testing.T) {
	meta := `&lt;DIDL-Lite&gt;&lt;item&gt;&lt;song:actualQuality&gt;7&lt;/song:actualQuality&gt;` +
		`&lt;song:bitrate&gt;1499&lt;/song:bitrate&gt;&lt;song:format_s&gt;24&lt;/song:format_s&gt;` +
		`&lt;song:rate_hz&gt;48000&lt;/song:rate_hz&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;`
	if got := parseFormat(meta); got != (Format{Rate: 48000, Bits: 24, Kbps: 1499}) {
		t.Errorf("escaped: %+v", got)
	}
	if got := parseFormat(`<song:rate_hz>44100</song:rate_hz><song:format_s></song:format_s>`); got != (Format{Rate: 44100}) {
		t.Errorf("plain: %+v", got)
	}
	if got := parseFormat(""); got != (Format{}) {
		t.Errorf("empty: %+v", got)
	}
}
