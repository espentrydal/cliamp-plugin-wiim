package main

import (
	"encoding/xml"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

// Service identifies a UPnP service on the device.
type Service struct {
	Type    string // for example urn:schemas-upnp-org:service:AVTransport:1
	Control string // control URL path
}

var (
	avTransport      = Service{"urn:schemas-upnp-org:service:AVTransport:1", "/upnp/control/rendertransport1"}
	renderingControl = Service{"urn:schemas-upnp-org:service:RenderingControl:1", "/upnp/control/rendercontrol1"}
)

// Arg is one SOAP argument. Order matters to some devices, so arguments are a slice.
type Arg struct{ Name, Value string }

// Poster sends an HTTP POST and returns the status and body.
type Poster func(url string, headers map[string]string, body string) (int, string, error)

// Device talks to one UPnP renderer.
type Device struct {
	Address string // IP:port
	Post    Poster
	Sleep   func(time.Duration) // waits between retries; nil retries at once
}

func envelope(svc Service, action string, args []Arg) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&b, `<u:%s xmlns:u="%s">`, action, svc.Type)
	for _, a := range args {
		fmt.Fprintf(&b, "<%s>%s</%s>", a.Name, html.EscapeString(a.Value), a.Name)
	}
	fmt.Fprintf(&b, "</u:%s></s:Body></s:Envelope>", action)
	return b.String()
}

// Call runs one SOAP action and returns the response arguments by name.
func (d Device) Call(svc Service, action string, args ...Arg) (map[string]string, error) {
	if d.Address == "" {
		return nil, fmt.Errorf("wiim: no device address configured")
	}
	headers := map[string]string{
		"Content-Type": `text/xml; charset="utf-8"`,
		"SOAPACTION":   fmt.Sprintf(`"%s#%s"`, svc.Type, action),
	}
	// The WiiM drops its connections for a moment after it switches source,
	// so the next request can fail with EOF. Retry transport errors briefly.
	var (
		status int
		body   string
		err    error
	)
	for attempt := range 3 {
		if attempt > 0 && d.Sleep != nil {
			d.Sleep(time.Duration(attempt) * 150 * time.Millisecond)
		}
		status, body, err = d.Post("http://"+d.Address+svc.Control, headers, envelope(svc, action, args))
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("wiim: %s: %w", action, err)
	}
	if status != 200 {
		return nil, fmt.Errorf("wiim: %s: HTTP %d: %s", action, status, faultText(body))
	}
	return parseResponse(body)
}

// parseResponse collects the child elements of the action response element.
func parseResponse(body string) (map[string]string, error) {
	dec := xml.NewDecoder(strings.NewReader(body))
	out := map[string]string{}
	depth := 0
	var name string
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 4 { // Envelope > Body > Response > Arg
				name = t.Name.Local
				text.Reset()
			}
		case xml.CharData:
			if depth == 4 {
				text.Write(t)
			}
		case xml.EndElement:
			if depth == 4 {
				out[name] = text.String()
			}
			depth--
		}
	}
	if depth != 0 && len(out) == 0 {
		return nil, fmt.Errorf("wiim: malformed SOAP response")
	}
	return out, nil
}

func faultText(body string) string {
	r, _ := parseResponse(body)
	if s := r["detail"]; s != "" {
		return s
	}
	if s := r["faultstring"]; s != "" {
		return s
	}
	if len(body) > 200 {
		body = body[:200]
	}
	return body
}

var instance = Arg{"InstanceID", "0"}

func (d Device) Play() error {
	_, err := d.Call(avTransport, "Play", instance, Arg{"Speed", "1"})
	return err
}

func (d Device) Pause() error { _, err := d.Call(avTransport, "Pause", instance); return err }
func (d Device) Stop() error  { _, err := d.Call(avTransport, "Stop", instance); return err }
func (d Device) Next() error  { _, err := d.Call(avTransport, "Next", instance); return err }
func (d Device) Prev() error  { _, err := d.Call(avTransport, "Previous", instance); return err }

func (d Device) Volume() (int, error) {
	r, err := d.Call(renderingControl, "GetVolume", instance, Arg{"Channel", "Master"})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(r["CurrentVolume"]))
}

func (d Device) SetVolume(v int) error {
	v = min(max(v, 0), 100)
	_, err := d.Call(renderingControl, "SetVolume", instance, Arg{"Channel", "Master"}, Arg{"DesiredVolume", strconv.Itoa(v)})
	return err
}

// State returns the transport state, for example PLAYING or PAUSED_PLAYBACK.
func (d Device) State() (string, error) {
	t, err := d.Call(avTransport, "GetTransportInfo", instance)
	if err != nil {
		return "", err
	}
	return t["CurrentTransportState"], nil
}

// Status is what the device plays now.
type Status struct {
	State                string // PLAYING, PAUSED_PLAYBACK, STOPPED, TRANSITIONING, NO_MEDIA_PRESENT
	Title, Artist, Album string
	Position, Duration   string // H:MM:SS
	Volume               int
}

func (d Device) Status() (Status, error) {
	var s Status
	t, err := d.Call(avTransport, "GetTransportInfo", instance)
	if err != nil {
		return s, err
	}
	s.State = t["CurrentTransportState"]
	p, err := d.Call(avTransport, "GetPositionInfo", instance)
	if err != nil {
		return s, err
	}
	s.Position, s.Duration = p["RelTime"], p["TrackDuration"]
	s.Title, s.Artist, s.Album = parseDIDL(p["TrackMetaData"])
	if v, err := d.Volume(); err == nil {
		s.Volume = v
	}
	return s, nil
}

// parseDIDL reads title, artist and album from DIDL-Lite metadata.
func parseDIDL(meta string) (title, artist, album string) {
	if strings.TrimSpace(meta) == "" || meta == "NOT_IMPLEMENTED" {
		return
	}
	dec := xml.NewDecoder(strings.NewReader(meta))
	dec.Strict = false
	var cur string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			cur = t.Name.Local
		case xml.CharData:
			v := strings.TrimSpace(string(t))
			if v == "" {
				continue
			}
			switch cur {
			case "title":
				title = v
			case "artist", "creator":
				if artist == "" {
					artist = v
				}
			case "album":
				album = v
			}
		case xml.EndElement:
			cur = ""
		}
	}
	return clean(title), clean(artist), clean(album)
}

// clean drops the device's placeholder for missing values.
func clean(s string) string {
	if s == "unknow" || s == "unknown" {
		return ""
	}
	return s
}
