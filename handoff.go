package main

import (
	"fmt"
	"html"
	"net/url"
	"strings"
)

// Track is a queue entry as cliamp's queue.list returns it.
type Track struct {
	Path        string  `json:"path"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Duration    float64 `json:"duration"`
	AlbumArtURL string  `json:"album_art_url"`
	Index       int     `json:"index"`
	Queued      bool    `json:"queued"`
}

// Kind says how a track reaches the device.
type Kind int

const (
	Unsupported Kind = iota
	Qobuz            // the device's own Qobuz integration plays the ID
	URL              // the device fetches an HTTP(S) URL
)

func (k Kind) String() string {
	return [...]string{"unsupported", "Qobuz", "URL"}[k]
}

// classify returns how a track path is handed to the device, and the value to hand over.
func classify(path string) (Kind, string) {
	for _, prefix := range []string{"plugin://qobuz/", "qobuz://track/", providerPath} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			id, err := url.PathUnescape(rest)
			if err != nil || id == "" || (prefix == providerPath && isAlbumID(id)) {
				return Unsupported, ""
			}
			return Qobuz, id
		}
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return URL, path
	}
	return Unsupported, ""
}

// maxQueue bounds the tracks sent in one hand-off.
const maxQueue = 200

// Run is a stretch of the queue that one adapter hands over.
type Run struct {
	Kind   Kind
	Tracks []Track
	Values []string // Qobuz IDs or URLs, parallel to Tracks
}

// plan picks the tracks from start onward that share the start track's kind.
func plan(tracks []Track, start int) (Run, error) {
	if start < 0 || start >= len(tracks) {
		return Run{}, fmt.Errorf("wiim: the queue is empty")
	}
	kind, _ := classify(tracks[start].Path)
	if kind == Unsupported {
		return Run{}, fmt.Errorf("wiim: cannot hand %q to the device: only Qobuz tracks and HTTP streams are supported", tracks[start].Title)
	}
	r := Run{Kind: kind}
	for _, t := range tracks[start:] {
		k, v := classify(t.Path)
		if k != kind || len(r.Tracks) == maxQueue {
			break
		}
		r.Tracks = append(r.Tracks, t)
		r.Values = append(r.Values, v)
	}
	return r, nil
}

func esc(s string) string { return html.EscapeString(s) }

// didl describes one track for the device's display.
func didl(t Track, res string) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">`)
	b.WriteString(`<item id="0" parentID="-1" restricted="1">`)
	fmt.Fprintf(&b, "<dc:title>%s</dc:title>", esc(t.Title))
	if t.Artist != "" {
		fmt.Fprintf(&b, "<upnp:artist>%s</upnp:artist><dc:creator>%s</dc:creator>", esc(t.Artist), esc(t.Artist))
	}
	if t.Album != "" {
		fmt.Fprintf(&b, "<upnp:album>%s</upnp:album>", esc(t.Album))
	}
	if t.AlbumArtURL != "" {
		fmt.Fprintf(&b, "<upnp:albumArtURI>%s</upnp:albumArtURI>", esc(t.AlbumArtURL))
	}
	b.WriteString("<upnp:class>object.item.audioItem.musicTrack</upnp:class>")
	if res != "" {
		fmt.Fprintf(&b, `<res protocolInfo="http-get:*:*:*">%s</res>`, esc(res))
	}
	b.WriteString("</item></DIDL-Lite>")
	return b.String()
}

// queueName names the device queue that the plugin replaces on each send.
const queueName = "cliamp"

// queueContext builds the PlayQueue document for Qobuz IDs.
func queueContext(r Run) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><PlayList>`)
	fmt.Fprintf(&b, "<ListName>%s</ListName><ListInfo>", queueName)
	b.WriteString("<QueueVersion>2.0</QueueVersion><SourceName>Qobuz</SourceName>")
	fmt.Fprintf(&b, "<TotalNumber>%d</TotalNumber><TrackNumber>%d</TrackNumber>", len(r.Tracks), len(r.Tracks))
	b.WriteString("<LastPlayIndex>1</LastPlayIndex></ListInfo><Tracks>")
	for i, t := range r.Tracks {
		n := i + 1
		fmt.Fprintf(&b, "<Track%d><Id>%s</Id><URL></URL><Metadata>%s</Metadata><Source>Qobuz</Source></Track%d>",
			n, esc(r.Values[i]), esc(didl(t, "")), n)
	}
	b.WriteString("</Tracks></PlayList>")
	return b.String()
}

var playQueue = Service{"urn:schemas-wiimu-com:service:PlayQueue:1", "/upnp/control/PlayQueue1"}

// PlayQobuz replaces the plugin's device queue with the run and starts the first track.
func (d Device) PlayQobuz(r Run) error {
	if _, err := d.Call(playQueue, "CreateQueue", Arg{"QueueContext", queueContext(r)}); err != nil {
		return err
	}
	_, err := d.Call(playQueue, "PlayQueueWithIndex", Arg{"QueueName", queueName}, Arg{"Index", "1"})
	return err
}

// PlayURL makes the device fetch and play one URL.
func (d Device) PlayURL(t Track, u string) error {
	if _, err := d.Call(avTransport, "SetAVTransportURI", instance,
		Arg{"CurrentURI", u}, Arg{"CurrentURIMetaData", didl(t, u)}); err != nil {
		return err
	}
	return d.Play()
}

// SetNextURL arms the URL that the device plays when the current one ends.
func (d Device) SetNextURL(t Track, u string) error {
	_, err := d.Call(avTransport, "SetNextAVTransportURI", instance,
		Arg{"NextURI", u}, Arg{"NextURIMetaData", didl(t, u)})
	return err
}

// CurrentURI returns the URI the device plays now.
func (d Device) CurrentURI() (string, error) {
	p, err := d.Call(avTransport, "GetPositionInfo", instance)
	if err != nil {
		return "", err
	}
	return p["TrackURI"], nil
}

// URLSession follows a URL run on the device and arms each next URL.
type URLSession struct {
	Run   Run
	Pos   int // index in Run of the track the device plays
	Armed int // index in Run of the track armed as next, or 0 for none
}

// Advance moves Pos to the device's current URI. It returns the index of the
// track to arm next, or ok false when nothing new needs arming.
func (s *URLSession) Advance(current string) (next int, ok bool) {
	for i := s.Pos; i < len(s.Run.Values); i++ {
		if s.Run.Values[i] == current {
			s.Pos = i
			break
		}
	}
	next = s.Pos + 1
	if next >= len(s.Run.Values) || next == s.Armed {
		return 0, false
	}
	return next, true
}

// Step moves Pos by delta for next or previous. It returns false at either end.
// The device holds one URL at a time, so its own Next does not reach the run.
func (s *URLSession) Step(delta int) bool {
	i := s.Pos + delta
	if i < 0 || i >= len(s.Run.Values) {
		return false
	}
	s.Pos, s.Armed = i, 0
	return true
}
