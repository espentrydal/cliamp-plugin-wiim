package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Set WIIM_ADDR=IP:port to run these against a real device. They change what it plays.
func realDevice(t *testing.T) Device {
	addr := os.Getenv("WIIM_ADDR")
	if addr == "" {
		t.Skip("WIIM_ADDR not set")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	return Device{Address: addr, Sleep: time.Sleep, Post: func(url string, h map[string]string, body string) (int, string, error) {
		req, err := http.NewRequest("POST", url, strings.NewReader(body))
		if err != nil {
			return 0, "", err
		}
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), err
	}}
}

func waitPlaying(t *testing.T, d Device) Status {
	t.Helper()
	var s Status
	for range 20 {
		time.Sleep(500 * time.Millisecond)
		var err error
		if s, err = d.Status(); err == nil && s.State == "PLAYING" {
			return s
		}
	}
	t.Fatalf("device did not start: %+v", s)
	return s
}

func TestDeviceQobuz(t *testing.T) {
	d := realDevice(t)
	ids := strings.Split(os.Getenv("WIIM_QOBUZ_IDS"), ",")
	if ids[0] == "" {
		t.Skip("WIIM_QOBUZ_IDS not set")
	}
	r := Run{Kind: Qobuz}
	for i, id := range ids {
		r.Tracks = append(r.Tracks, Track{Title: "cliamp test " + string(rune('A'+i)), Artist: "cliamp", Album: "plugin test"})
		r.Values = append(r.Values, id)
	}
	if err := d.PlayQobuz(r); err != nil {
		t.Fatal(err)
	}
	s := waitPlaying(t, d)
	t.Logf("playing: %+v", s)
	if err := d.Pause(); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceURL(t *testing.T) {
	d := realDevice(t)
	u := os.Getenv("WIIM_URL")
	if u == "" {
		t.Skip("WIIM_URL not set")
	}
	tr := Track{Title: "cliamp URL test", Artist: "cliamp"}
	if err := d.PlayURL(tr, u); err != nil {
		t.Fatal(err)
	}
	s := waitPlaying(t, d)
	cur, _ := d.CurrentURI()
	t.Logf("playing: %+v uri=%s", s, cur)
	if err := d.SetNextURL(tr, u); err != nil {
		t.Errorf("SetNextURL: %v", err)
	}
	if err := d.Pause(); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceSearch(t *testing.T) {
	d := realDevice(t)
	q := os.Getenv("WIIM_SEARCH")
	if q == "" {
		t.Skip("WIIM_SEARCH not set")
	}
	muted, err := d.Mute()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetMute(true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Pause(); _ = d.SetMute(muted) }()
	if err := d.CreateQueue(searchContext(q)); err != nil {
		t.Fatal(err)
	}
	var found []Result
	for range 8 {
		time.Sleep(time.Second)
		var n int
		if n, found, err = d.BrowseQueue(searchQueue, 1, maxResults); err == nil && n > 0 {
			break
		}
	}
	if len(found) == 0 {
		t.Fatalf("no results, err %v", err)
	}
	t.Logf("%d results, first %+v", len(found), found[0])
	if found[0].ID == "" || found[0].Title == "" || found[0].AlbumID == "" {
		t.Errorf("incomplete result %+v", found[0])
	}
}
