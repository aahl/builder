// Modified or added for XiaoSeek LX04, 2026-11-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xiaobot"
)

func TestLoadMCPToolsSkipsDisabledAndBrokenServers(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&call)
		w.Header().Set("Content-Type", "application/json")
		switch call.Method {
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
				"tools": []map[string]any{{"name": "light.on", "description": "开灯", "inputSchema": map[string]any{"type": "object"}}},
			}})
		case "tools/call":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
				"content": []map[string]string{{"type": "text", "text": "ok:" + call.Params.Name}},
			}})
		}
	}))
	defer ok.Close()

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: {}\n\n"))
	}))
	defer broken.Close()

	cfg := &xiaobot.Config{MCPServers: []xiaobot.MCPServer{
		{Name: "home", URL: ok.URL, TimeoutSec: 2},
		{Name: "stream", URL: broken.URL, TimeoutSec: 2},
		{Name: "off", URL: ok.URL, Disabled: true},
	}}
	tools := loadMCPTools(cfg)
	if len(tools) != 1 {
		t.Fatalf("expected one tool, got %d", len(tools))
	}
	if tools[0].Name != "mcp__home__light_on" {
		t.Fatalf("bad name %q", tools[0].Name)
	}
	if !strings.Contains(tools[0].Definition.Function.Description, "[home]") {
		t.Fatalf("description lacks server tag: %q", tools[0].Definition.Function.Description)
	}
	text, isError, err := tools[0].Call(context.Background(), json.RawMessage(`{}`))
	if err != nil || isError || text != "ok:light.on" {
		t.Fatalf("call = %q %v %v", text, isError, err)
	}
}
