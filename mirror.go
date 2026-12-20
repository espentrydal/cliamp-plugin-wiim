package main

import (
	"encoding/binary"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The provider gives cliamp a silent WAV for each WiiM track, so cliamp keeps
// the clock, the queue and the keys while the device plays the real audio.
// The silence is a little longer than the track: the device then always
// reaches the end first, and the plugin moves cliamp on.
const (
	silenceRate  = 8000 // samples per second, 8-bit mono: 8 kB per second (1 kHz broke the clock)
	silencePad   = 6    // seconds after the end of the track
	fallbackSecs = 60 * 60
	providerPath = "plugin://wiim/"
)

func silenceSize(secs int) int64 { return 44 + int64(silenceRate)*int64(secs) }

// wavHeader is the 44-byte header of a silent stream of size bytes.
func wavHeader(size int64) []byte {
	h := make([]byte, 44)
	data := uint32(size - 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36+data)
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:], 1) // mono
	binary.LittleEndian.PutUint32(h[24:], silenceRate)
	binary.LittleEndian.PutUint32(h[28:], silenceRate) // byte rate
	binary.LittleEndian.PutUint16(h[32:], 1)           // block align
	binary.LittleEndian.PutUint16(h[34:], 8)           // bits per sample
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], data)
	return h
}

// silence returns the bytes of a silent stream of size bytes from offset on.
func silence(size, offset, limit int64) []byte {
	if offset < 0 || offset >= size || limit <= 0 {
		return nil
	}
	n := min(limit, size-offset)
	out := make([]byte, n)
	for i := range out {
		out[i] = 0x80 // silence in unsigned 8-bit PCM
	}
	if offset < 44 {
		copy(out, wavHeader(size)[offset:])
	}
	return out
}

// streamToken names a silent stream; the read calls carry it back.
func streamToken(secs int, id string) string { return fmt.Sprintf("silence/%d/%s", secs, id) }

// tokenSize returns the byte size of the stream that a token names.
func tokenSize(token string) int64 {
	var secs int
	if _, err := fmt.Sscanf(token, "silence/%d/", &secs); err != nil || secs <= 0 {
		return 0
	}
	return silenceSize(secs)
}

// clockSecs parses an AVTransport time such as 0:09:07.
func clockSecs(s string) float64 {
	var h, m int
	var sec float64
	if n, _ := fmt.Sscanf(strings.TrimSpace(s), "%d:%d:%f", &h, &m, &sec); n != 3 {
		return 0
	}
	return float64(h*3600+m*60) + sec
}

// providerID returns the Qobuz ID of a WiiM provider track path.
func providerID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, providerPath)
	if !ok {
		return "", false
	}
	id, err := url.PathUnescape(rest)
	return id, err == nil && id != ""
}

// deviceTrackID returns the Qobuz ID in a device TrackURI (eid=...).
func deviceTrackID(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	return u.Query().Get("eid")
}

// Mirror tracks which cliamp tracks the device holds as its queue.
type Mirror struct {
	Run    Run      // the run on the device
	IDs    []string // Qobuz IDs of the run on the device
	Pos    int      // index in IDs that the device plays
	Paused bool
}

// Active reports whether the device follows cliamp.
func (m *Mirror) Active() bool { return len(m.IDs) > 0 }

// OnTrack decides what a cliamp track change means for the device. It
// returns the 1-based device queue index to play, or 0 with replace true to
// send a new queue, or 0 and false when the device already plays the track.
func (m *Mirror) OnTrack(id string) (index int, replace bool) {
	if m.Active() && m.Pos < len(m.IDs) && m.IDs[m.Pos] == id {
		return 0, false
	}
	for i := m.Pos + 1; i < len(m.IDs); i++ {
		if m.IDs[i] == id {
			m.Pos = i
			return i + 1, false
		}
	}
	for i := 0; i < m.Pos && i < len(m.IDs); i++ {
		if m.IDs[i] == id {
			m.Pos = i
			return i + 1, false
		}
	}
	return 0, true
}

// volumeDelta converts a cliamp dB volume change into a bounded WiiM volume
// step (0–100 scale), so a large jump in cliamp cannot blast the amplifier.
func volumeDelta(deltaDB float64) int {
	const (
		unitsPerDB = 3
		maxStep    = 15
	)
	step := int(math.Round(deltaDB * unitsPerDB))
	return min(max(step, -maxStep), maxStep)
}

// OnDevice reports how many tracks ahead in the run the device moved by
// itself (1 on a normal track change, >1 after a wake from sleep), or 0 when
// it did not advance.
func (m *Mirror) OnDevice(id string) int {
	if !m.Active() || id == "" {
		return 0
	}
	for i := m.Pos + 1; i < len(m.IDs); i++ {
		if m.IDs[i] == id {
			delta := i - m.Pos
			m.Pos = i
			return delta
		}
	}
	return 0
}

// relTime formats a position for the AVTransport Seek action.
func relTime(secs float64) string {
	d := time.Duration(max(secs, 0) * float64(time.Second)).Round(time.Second)
	return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
}

// Where reports the Qobuz ID, position and duration of the device's track.
func (d Device) Where() (id string, pos, dur float64, err error) {
	p, err := d.Call(avTransport, "GetPositionInfo", instance)
	if err != nil {
		return "", 0, 0, err
	}
	return deviceTrackID(p["TrackURI"]), clockSecs(p["RelTime"]), clockSecs(p["TrackDuration"]), nil
}

// Seek moves the device to a position in the current track.
func (d Device) Seek(secs float64) error {
	_, err := d.Call(avTransport, "Seek", instance, Arg{"Unit", "REL_TIME"}, Arg{"Target", relTime(secs)})
	return err
}

// Resume is what the device played before a lookup took it over.
type Resume struct {
	// Context rebuilds the queue: the device keeps only its current queue,
	// so the lookup queue replaces it.
	Context string
	Queue   string
	Index   int // 1-based
	ID      string
	Pos     float64
	Paused  bool
	// Clock, when set, gives the position that the track should be at now,
	// such as the clock of the player that the device follows.
	Clock func() float64
}

// Lookup makes the device run a SearchUrl queue and returns its tracks. The
// device starts the queue, so Lookup mutes it, waits for the tracks, repeats
// the pause until it holds, puts back what played before (when r is set)
// and only then unmutes.
func (d Device) Lookup(name, context string, r *Resume) ([]Result, error) {
	muted, err := d.Mute()
	if err != nil {
		return nil, err
	}
	if r != nil && !r.Paused {
		if _, pos, _, err := d.Where(); err == nil {
			r.Pos = pos
		}
	}
	started := time.Now()
	if !muted {
		if err := d.SetMute(true); err != nil {
			return nil, err
		}
	}
	defer func() { _ = d.SetMute(muted) }()
	if err := d.CreateQueue(context); err != nil {
		return nil, err
	}
	var found []Result
	for range lookupTries {
		d.Sleep(time.Second)
		var n int
		if n, found, err = d.BrowseQueue(name, 1, maxResults); err == nil && n > 0 {
			break
		}
	}
	held := false
	for range lookupTries {
		_ = d.Pause()
		d.Sleep(500 * time.Millisecond)
		if s, err := d.State(); err == nil && s != "PLAYING" && s != "TRANSITIONING" {
			held = true
			break
		}
	}
	if !held {
		_ = d.Stop()
	}
	if r != nil {
		d.resume(*r, time.Since(started))
	}
	return found, nil
}

// resume plays the old track again at its old position, still muted.
func (d Device) resume(r Resume, gone time.Duration) {
	if d.CreateQueue(r.Context) != nil || d.PlayQueueIndex(r.Queue, r.Index) != nil {
		return
	}
	// A seek sent while the device still loads the queue is lost.
	for range 2 * lookupTries {
		d.Sleep(500 * time.Millisecond)
		if s, err := d.State(); err != nil || s != "PLAYING" {
			continue
		}
		if id, _, dur, err := d.Where(); err == nil && id == r.ID && dur > 0 {
			break
		}
	}
	pos := r.Pos
	switch {
	case r.Clock != nil:
		pos = r.Clock() + resumeLag
	case !r.Paused:
		pos += gone.Seconds()
	}
	if pos > 1 {
		_ = d.Seek(pos)
	}
	if r.Paused {
		for range lookupTries {
			_ = d.Pause()
			d.Sleep(500 * time.Millisecond)
			if s, err := d.State(); err == nil && s != "PLAYING" && s != "TRANSITIONING" {
				return
			}
		}
	}
}

const (
	lookupTries = 8
	resumeLag   = 1 // seconds the device needs to start again after a seek
)

// Format is the audio format that the device reports for its track. Zero
// fields are unknown. The values are the device's own: rate_hz, format_s and
// bitrate from the track metadata of GetInfoEx.
type Format struct {
	Rate, Bits, Kbps int
}

var formatField = regexp.MustCompile(`<song:(rate_hz|format_s|bitrate)>\s*(\d+)\s*<`)

// parseFormat reads the format fields from GetInfoEx track metadata.
func parseFormat(meta string) Format {
	var f Format
	for _, m := range formatField.FindAllStringSubmatch(html.UnescapeString(meta), -1) {
		n, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "rate_hz":
			f.Rate = n
		case "format_s":
			f.Bits = n
		case "bitrate":
			f.Kbps = n
		}
	}
	return f
}

// Format asks the device for the format of the track it plays.
func (d Device) Format() (Format, error) {
	r, err := d.Call(avTransport, "GetInfoEx", instance)
	if err != nil {
		return Format{}, err
	}
	return parseFormat(r["TrackMetaData"]), nil
}
