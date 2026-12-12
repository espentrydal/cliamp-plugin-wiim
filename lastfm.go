package main

import (
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
)

// Last.fm knows tracks by name only. A Last.fm track gets a provider ID that
// holds artist and title; the plugin finds the Qobuz track through the device
// search when cliamp starts it.
const (
	lastfmPrefix   = "lf:"
	lastfmPlaylist = "lastfm-recent"
	lastfmAPI      = "https://ws.audioscrobbler.com/2.0/"
	lastfmLimit    = 50
)

// Played is one track from the Last.fm history.
type Played struct{ Artist, Title, Album string }

func lastfmID(p Played) string { return lastfmPrefix + p.Artist + "\t" + p.Title }

// parseLastfmID returns artist and title from a Last.fm provider ID.
func parseLastfmID(id string) (artist, title string, ok bool) {
	rest, ok := strings.CutPrefix(id, lastfmPrefix)
	if !ok {
		return "", "", false
	}
	artist, title, ok = strings.Cut(rest, "\t")
	return artist, title, ok && title != ""
}

func recentURL(user, key string) string {
	q := url.Values{"method": {"user.getrecenttracks"}, "user": {user}, "api_key": {key}, "format": {"json"}, "limit": {"50"}}
	return lastfmAPI + "?" + q.Encode()
}

// parseRecent reads user.getRecentTracks and drops repeats, newest first.
func parseRecent(body []byte) ([]Played, string) {
	var r struct {
		Message string `json:"message"`
		Recent  struct {
			Track []struct {
				Name   string `json:"name"`
				Artist struct {
					Text string `json:"#text"`
				} `json:"artist"`
				Album struct {
					Text string `json:"#text"`
				} `json:"album"`
			} `json:"track"`
		} `json:"recenttracks"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, "unreadable answer from Last.fm"
	}
	seen := map[string]bool{}
	var out []Played
	for _, t := range r.Recent.Track {
		p := Played{Artist: t.Artist.Text, Title: t.Name, Album: t.Album.Text}
		k := norm(p.Artist) + "\t" + norm(p.Title)
		if p.Title == "" || seen[k] || len(out) == lastfmLimit {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out, r.Message
}

// norm lowercases and keeps letters and digits only.
func norm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// bestMatch picks the search result for a track known by name: the same
// title and artist first, then the same title, then the first result.
func bestMatch(rs []Result, artist, title string) (Result, bool) {
	if len(rs) == 0 {
		return Result{}, false
	}
	a, t := norm(artist), norm(title)
	for _, r := range rs {
		if norm(r.Title) == t && norm(r.Artist) == a {
			return r, true
		}
	}
	for _, r := range rs {
		if norm(r.Title) == t {
			return r, true
		}
	}
	return rs[0], true
}
