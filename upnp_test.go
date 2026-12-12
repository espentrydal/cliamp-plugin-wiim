package main

import (
	"io"
	"strings"
	"testing"
)

type fake struct {
	url, action, body string
	status            int
	reply             string
}

func (f *fake) post(url string, h map[string]string, body string) (int, string, error) {
	f.url, f.action, f.body = url, h["SOAPACTION"], body
	if f.status == 0 {
		return 200, f.reply, nil
	}
	return f.status, f.reply, nil
}

func reply(action string, inner string) string {
	return `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action +
		`Response xmlns:u="urn:x">` + inner + `</u:` + action + `Response></s:Body></s:Envelope>`
}

func TestCallBuildsRequest(t *testing.T) {
	f := &fake{reply: reply("SetVolume", "")}
	d := Device{Address: "192.0.2.10:49152", Post: f.post}
	if err := d.SetVolume(150); err != nil {
		t.Fatal(err)
	}
	if f.url != "http://192.0.2.10:49152/upnp/control/rendercontrol1" {
		t.Errorf("url = %q", f.url)
	}
	if f.action != `"urn:schemas-upnp-org:service:RenderingControl:1#SetVolume"` {
		t.Errorf("SOAPACTION = %q", f.action)
	}
	if !strings.Contains(f.body, "<DesiredVolume>100</DesiredVolume>") {
		t.Errorf("volume not clamped: %s", f.body)
	}
}

func TestCallErrors(t *testing.T) {
	if _, err := (Device{}).Call(avTransport, "Play"); err == nil {
		t.Error("want error without address")
	}
	f := &fake{status: 500, reply: reply("Fault", "<faultstring>UPnPError</faultstring>")}
	_, err := Device{Address: "x:1", Post: f.post}.Call(avTransport, "Play")
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("err = %v", err)
	}
}

func TestEscapesArguments(t *testing.T) {
	got := envelope(avTransport, "X", []Arg{{"A", `<b>&"`}})
	if !strings.Contains(got, "<A>&lt;b&gt;&amp;&#34;</A>") {
		t.Errorf("not escaped: %s", got)
	}
}

func TestParseDIDL(t *testing.T) {
	meta := `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"><item id=""><dc:title>Song</dc:title><upnp:artist>Band</upnp:artist><upnp:album>Record</upnp:album></item></DIDL-Lite>`
	tests := []struct{ in, title, artist, album string }{
		{meta, "Song", "Band", "Record"},
		{"", "", "", ""},
		{"NOT_IMPLEMENTED", "", "", ""},
		{strings.ReplaceAll(meta, "Song", "unknow"), "", "Band", "Record"},
	}
	for _, tc := range tests {
		ti, ar, al := parseDIDL(tc.in)
		if ti != tc.title || ar != tc.artist || al != tc.album {
			t.Errorf("parseDIDL = %q %q %q, want %q %q %q", ti, ar, al, tc.title, tc.artist, tc.album)
		}
	}
}

func TestParseVolume(t *testing.T) {
	tests := []struct {
		in      string
		cur     int
		want    int
		wantErr bool
	}{
		{"40", 10, 40, false}, {"+5", 10, 15, false}, {"-5", 10, 5, false}, {"x", 10, 0, true},
	}
	for _, tc := range tests {
		got, err := parseVolume(tc.in, tc.cur)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("parseVolume(%q) = %d, %v", tc.in, got, err)
		}
	}
}

func TestFormatStatus(t *testing.T) {
	got := formatStatus(Status{State: "PLAYING", Title: "Song", Artist: "Band", Position: "0:01:00", Duration: "0:03:00", Volume: 40})
	want := "playing, volume 40\nSong - Band\n0:01:00 / 0:03:00"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCallRetriesTransportErrors(t *testing.T) {
	calls := 0
	d := Device{Address: "x:1", Post: func(string, map[string]string, string) (int, string, error) {
		calls++
		if calls < 3 {
			return 0, "", io.EOF
		}
		return 200, reply("Play", ""), nil
	}}
	if err := d.Play(); err != nil || calls != 3 {
		t.Errorf("err = %v, calls = %d", err, calls)
	}
}
