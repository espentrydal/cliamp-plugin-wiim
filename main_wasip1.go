package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	cliamp "github.com/espentrydal/cliamp-plugin-wiim/sdk"
)

func main() {}

func init() { cliamp.Handle = handle }

const followTimer = "follow"

// session follows a URL hand-off between callbacks. The host keeps the module alive.
var session *URLSession

func hostPost(url string, headers map[string]string, body string) (int, string, error) {
	var r struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	err := cliamp.Call("http.post", map[string]any{"url": url, "headers": headers, "body": body}, &r)
	return r.Status, r.Body, err
}

func hostSleep(d time.Duration) {
	_ = cliamp.Call("sleep", map[string]any{"seconds": d.Seconds()}, nil)
}

func device() Device {
	var cfg map[string]string
	_ = cliamp.Call("config", map[string]any{}, &cfg)
	return Device{Address: strings.TrimSpace(cfg["address"]), Post: hostPost, Sleep: hostSleep}
}

func message(text string) {
	_ = cliamp.Call("ui.message", map[string]any{"text": text, "seconds": 4}, nil)
}

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "key":
		var k struct{ Key string }
		_ = json.Unmarshal(params, &k)
		if k.Key == "alt+f" {
			openSearch("")
			return nil, nil
		}
		out, err := send(device())
		if err != nil {
			message(err.Error())
			return nil, nil
		}
		message(out)
		return nil, nil
	case "timer":
		var p struct{ ID string }
		_ = json.Unmarshal(params, &p)
		switch p.ID {
		case followTimer:
			follow(device())
		case lookupTimer:
			pollLookup(device())
		}
		return nil, nil
	case "ui.result":
		var p struct {
			Token  string            `json:"token"`
			Action string            `json:"action"`
			Index  int               `json:"index"`
			Values map[string]string `json:"values"`
		}
		_ = json.Unmarshal(params, &p)
		onResult(p.Token, p.Action, p.Index, p.Values)
		return nil, nil
	}
	cmd, ok := strings.CutPrefix(method, "command.")
	if !ok {
		return nil, nil
	}
	var args []string
	_ = json.Unmarshal(params, &args)
	switch cmd {
	case "send":
		return send(device())
	case "search":
		q := strings.TrimSpace(strings.Join(args, " "))
		if q == "" {
			openSearch("")
			return "opened the search screen", nil
		}
		return "searching", startLookup(device(), &lookup{queue: searchQueue, query: q}, searchContext(q))
	case "next", "prev":
		if session != nil {
			return step(device(), map[string]int{"next": 1, "prev": -1}[cmd])
		}
	case "stop":
		stopFollowing()
	}
	return run(device(), cmd, args)
}

// send hands the cliamp queue, from the current track on, to the device.
func send(d Device) (string, error) {
	var tracks []Track
	if err := cliamp.Call("queue.list", map[string]any{}, &tracks); err != nil {
		return "", err
	}
	var q struct {
		Index int `json:"index"`
	}
	if err := cliamp.Call("queue.get", map[string]any{}, &q); err != nil {
		return "", err
	}
	r, err := plan(tracks, q.Index)
	if err != nil {
		return "", err
	}
	stopFollowing()
	_ = cliamp.Call("player.stop", map[string]any{}, nil)
	switch r.Kind {
	case Qobuz:
		err = d.PlayQobuz(r)
	case URL:
		err = d.PlayURL(r.Tracks[0], r.Values[0])
		if err == nil {
			session = &URLSession{Run: r}
			follow(d)
			// Keep following until the next send or stop, so next and prev
			// work on the last track too.
			_ = cliamp.Call("timer.every", map[string]any{"id": followTimer, "seconds": 5}, nil)
		}
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Sent %d %s track(s) to the WiiM", len(r.Tracks), r.Kind), nil
}

// step plays the next or previous URL of the sent run.
func step(d Device, delta int) (string, error) {
	s := session
	if !s.Step(delta) {
		return "no more tracks", nil
	}
	t := s.Run.Tracks[s.Pos]
	if err := d.PlayURL(t, s.Run.Values[s.Pos]); err != nil {
		return "", err
	}
	follow(d)
	return t.Title, nil
}

// follow arms the next URL when the device moves on.
func follow(d Device) {
	if session == nil {
		return
	}
	cur, err := d.CurrentURI()
	if err != nil {
		return
	}
	if next, ok := session.Advance(cur); ok {
		t := session.Run.Tracks[next]
		if d.SetNextURL(t, session.Run.Values[next]) == nil {
			session.Armed = next
		}
	}
}

func stopFollowing() {
	session = nil
	_ = cliamp.Call("timer.cancel", map[string]any{"id": followTimer}, nil)
}
