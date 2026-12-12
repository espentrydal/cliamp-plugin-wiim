package main

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Result is one track that the device found.
type Result struct {
	ID, Title, Artist, Album, AlbumID, Cover string
}

// Track turns a result into a queue track for a Qobuz hand-off.
func (r Result) Track() Track {
	return Track{Path: "plugin://qobuz/" + url.PathEscape(r.ID), Title: r.Title, Artist: r.Artist, Album: r.Album, AlbumArtURL: r.Cover}
}

const (
	searchQueue = "cliamp-search"
	albumQueue  = "cliamp-album"
	qobuzAPI    = "https://www.qobuz.com/api.json/0.2/"
	maxResults  = 50
)

// lookupContext builds a Qobuz queue that holds only a SearchUrl. The device
// runs the request with its own sign-in when CreateQueue starts the queue.
func lookupContext(name, endpoint string, params url.Values) string {
	params.Set("offset", "0")
	params.Set("limit", strconv.Itoa(maxResults))
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><PlayList>`)
	fmt.Fprintf(&b, "<ListName>%s</ListName><ListInfo>", esc(name))
	b.WriteString("<Radio>0</Radio><SourceName>Qobuz</SourceName><requestQuality>6</requestQuality>")
	fmt.Fprintf(&b, "<SearchUrl>%s</SearchUrl>", esc(qobuzAPI+endpoint+"?"+params.Encode()))
	b.WriteString("</ListInfo></PlayList>")
	return b.String()
}

func searchContext(query string) string {
	return lookupContext(searchQueue, "track/search", url.Values{"query": {query}})
}

func albumContext(albumID string) string {
	return lookupContext(albumQueue, "album/get", url.Values{"album_id": {albumID}})
}

// parseQueue reads the track count and tracks from a BrowseQueue(Ex) QueueContext.
func parseQueue(context string) (count int, results []Result) {
	dec := xml.NewDecoder(strings.NewReader(context))
	dec.Strict = false
	var path []string
	var cur *Result
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			text.Reset()
			if len(path) == 3 && path[1] == "Tracks" && strings.HasPrefix(t.Name.Local, "Track") {
				cur = &Result{}
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			name := t.Name.Local
			switch {
			case len(path) == 3 && path[1] == "ListInfo" && name == "TrackNumber":
				count, _ = strconv.Atoi(strings.TrimSpace(text.String()))
			case cur != nil && len(path) == 4 && name == "Id":
				cur.ID = strings.TrimSpace(text.String())
			case cur != nil && len(path) == 4 && name == "Metadata":
				readResultMeta(cur, text.String())
			case cur != nil && len(path) == 3:
				if cur.ID != "" {
					results = append(results, *cur)
				}
				cur = nil
			}
			if len(path) > 0 {
				path = path[:len(path)-1]
			}
		}
	}
	return count, results
}

// readResultMeta fills a result from the DIDL-Lite metadata of a queue track.
func readResultMeta(r *Result, meta string) {
	r.Title, r.Artist, r.Album = parseDIDL(meta)
	dec := xml.NewDecoder(strings.NewReader(meta))
	dec.Strict = false
	var cur string
	for {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			cur = t.Name.Local
		case xml.CharData:
			v := strings.TrimSpace(string(t))
			switch {
			case v == "":
			case cur == "albumid":
				r.AlbumID = v
			case cur == "albumArtURI":
				r.Cover = v
			}
		case xml.EndElement:
			cur = ""
		}
	}
}

// indexOf returns the 1-based queue index of a track ID, or 0 when absent.
func indexOf(results []Result, id string) int {
	for i, r := range results {
		if r.ID == id {
			return i + 1
		}
	}
	return 0
}

// CreateQueue stores a queue on the device and starts it.
func (d Device) CreateQueue(context string) error {
	_, err := d.Call(playQueue, "CreateQueue", Arg{"QueueContext", context})
	return err
}

// BrowseQueue reads up to n tracks of a device queue, from the 1-based index on.
func (d Device) BrowseQueue(name string, index, n int) (int, []Result, error) {
	r, err := d.Call(playQueue, "BrowseQueueEx", Arg{"QueueName", name},
		Arg{"TrackIndex", strconv.Itoa(index)}, Arg{"TrackNums", strconv.Itoa(n)})
	if err != nil {
		return 0, nil, err
	}
	// The device answers for its current queue when the name is unknown.
	if !strings.Contains(r["QueueContext"], "<ListName>"+esc(name)+"</ListName>") {
		return 0, nil, nil
	}
	count, results := parseQueue(r["QueueContext"])
	return count, results, nil
}

// PlayQueueIndex plays the track at the 1-based index of a device queue.
func (d Device) PlayQueueIndex(name string, index int) error {
	_, err := d.Call(playQueue, "PlayQueueWithIndex", Arg{"QueueName", name}, Arg{"Index", strconv.Itoa(index)})
	return err
}

func (d Device) Mute() (bool, error) {
	r, err := d.Call(renderingControl, "GetMute", instance, Arg{"Channel", "Master"})
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(r["CurrentMute"]) == "1", nil
}

func (d Device) SetMute(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := d.Call(renderingControl, "SetMute", instance, Arg{"Channel", "Master"}, Arg{"DesiredMute", v})
	return err
}
