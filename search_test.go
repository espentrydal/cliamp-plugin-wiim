package main

import (
	"html"
	"strconv"
	"strings"
	"testing"
)

// deviceQueue builds a QueueContext the way the device returns it: the DIDL
// metadata is escaped inside the queue document.
func deviceQueue(count int, tracks ...[2]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><PlayList><ListName>cliamp-search</ListName><ListInfo>`)
	b.WriteString("<SourceName>Qobuz</SourceName><TotalNumber>1000</TotalNumber><TrackNumber>")
	b.WriteString(strconv.Itoa(count) + "</TrackNumber></ListInfo><Tracks>")
	for i, t := range tracks {
		n := strconv.Itoa(i + 1)
		meta := `<?xml version="1.0" encoding="UTF-8"?><DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:song="www.wiimu.com/song/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"><item id=""><song:albumid>alb` + n +
			`</song:albumid><dc:title>` + html.EscapeString(t[1]) + `</dc:title><upnp:artist>Pires</upnp:artist><upnp:album>Mozart</upnp:album><upnp:albumArtURI>https://example.org/c.jpg</upnp:albumArtURI></item></DIDL-Lite>`
		b.WriteString("<Track" + n + "><Id>" + t[0] + "</Id><URL>https://example.org/x</URL><Metadata>" + html.EscapeString(meta) + "</Metadata><Source>Qobuz</Source></Track" + n + ">")
	}
	b.WriteString("</Tracks></PlayList>")
	return b.String()
}

func TestParseQueue(t *testing.T) {
	count, got := parseQueue(deviceQueue(2, [2]string{"111", "Concerto & Rondo"}, [2]string{"222", "Sonata"}))
	if count != 2 || len(got) != 2 {
		t.Fatalf("count %d, results %d", count, len(got))
	}
	want := Result{ID: "111", Title: "Concerto & Rondo", Artist: "Pires", Album: "Mozart", AlbumID: "alb1", Cover: "https://example.org/c.jpg"}
	if got[0] != want {
		t.Errorf("got %+v\nwant %+v", got[0], want)
	}
	if got[1].ID != "222" || got[1].AlbumID != "alb2" {
		t.Errorf("second = %+v", got[1])
	}
}

func TestParseQueueEmpty(t *testing.T) {
	if count, got := parseQueue(deviceQueue(0)); count != 0 || len(got) != 0 {
		t.Errorf("count %d, results %v", count, got)
	}
	if count, got := parseQueue(""); count != 0 || got != nil {
		t.Errorf("empty input: %d %v", count, got)
	}
}

func TestLookupContext(t *testing.T) {
	got := searchContext(`daft & punk`)
	for _, want := range []string{
		"<ListName>cliamp-search</ListName>", "<SourceName>Qobuz</SourceName>",
		"<SearchUrl>https://www.qobuz.com/api.json/0.2/track/search?limit=50&amp;offset=0&amp;query=daft+%26+punk</SearchUrl>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if !strings.Contains(albumContext("abc"), "album/get?album_id=abc&amp;limit=50") {
		t.Errorf("album context: %s", albumContext("abc"))
	}
}

func TestIndexOfAndTrack(t *testing.T) {
	rs := []Result{{ID: "1"}, {ID: "2"}}
	if indexOf(rs, "2") != 2 || indexOf(rs, "9") != 0 {
		t.Error("indexOf")
	}
	if p := (Result{ID: "42", Title: "T"}).Track().Path; p != "plugin://qobuz/42" {
		t.Errorf("path = %q", p)
	}
}
