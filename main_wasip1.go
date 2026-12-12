package main

import (
	"encoding/json"
	"strings"

	cliamp "github.com/espentrydal/cliamp-plugin-wiim/sdk"
)

func main() {}

func init() { cliamp.Handle = handle }

func hostPost(url string, headers map[string]string, body string) (int, string, error) {
	var r struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	err := cliamp.Call("http.post", map[string]any{"url": url, "headers": headers, "body": body}, &r)
	return r.Status, r.Body, err
}

func device() Device {
	var cfg map[string]string
	_ = cliamp.Call("config", map[string]any{}, &cfg)
	return Device{Address: strings.TrimSpace(cfg["address"]), Post: hostPost}
}

func handle(method string, params json.RawMessage) (any, error) {
	cmd, ok := strings.CutPrefix(method, "command.")
	if !ok {
		return nil, nil
	}
	var args []string
	_ = json.Unmarshal(params, &args)
	return run(device(), cmd, args)
}
