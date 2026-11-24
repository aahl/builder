// Modified or added for XiaoSeek LX04, 2026-11-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type rpcCall struct {
	Method string `json:"method"`
	ID     int64  `json:"id"`
	Params struct {
		Name string         `json:"name"`
		Meta map[string]any `json:"_meta"`
	} `json:"params"`
}

func decodeCall(t *testing.T, r *http.Request) rpcCall {
	t.Helper()
	var call rpcCall
	if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return call
}

func writeJSON(t *testing.T, w http.ResponseWriter, result any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
}

func TestModernEraListAndCall(t *testing.T) {
	var sawMeta, sawMethodHeader bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("MCP-Protocol-Version"); got != protocolVersion {
			t.Errorf("protocol header = %q", got)
		}
		accept := r.Header.Get("Accept")
		if !strings.Contains(accept, "application/json") || !strings.Contains(accept, "event-stream") {
			t.Errorf("accept header = %q", accept)
		}
		call := decodeCall(t, r)
		if r.Header.Get("Mcp-Method") != call.Method {
			t.Errorf("method header %q != %q", r.Header.Get("Mcp-Method"), call.Method)
		}
		if meta, ok := call.Params.Meta["io.modelcontextprotocol/protocolVersion"]; ok && meta == protocolVersion {
			sawMeta = true
		}
		switch call.Method {
		case "tools/list":
			writeJSON(t, w, map[string]any{"tools": []map[string]any{{"name": "light_on", "description": "开灯", "inputSchema": map[string]any{"type": "object"}}}})
		case "tools/call":
			if r.Header.Get("Mcp-Name") != call.Params.Name {
				t.Errorf("name header %q != %q", r.Header.Get("Mcp-Name"), call.Params.Name)
			}
			sawMethodHeader = true
			writeJSON(t, w, map[string]any{"content": []map[string]string{{"type": "text", "text": "已开灯"}}})
		default:
			t.Errorf("unexpected method %q", call.Method)
		}
	}))
	defer srv.Close()

	c, err := New(Server{Name: "home", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer x"}, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "light_on" {
		t.Fatalf("tools = %+v", tools)
	}
	text, isErr, err := c.CallTool(context.Background(), "light_on", json.RawMessage(`{"room":"客厅"}`))
	if err != nil || isErr || text != "已开灯" {
		t.Fatalf("call = %q %v %v", text, isErr, err)
	}
	if !sawMeta || !sawMethodHeader {
		t.Fatalf("meta=%v call=%v", sawMeta, sawMethodHeader)
	}
}

func TestLegacyFallbackUsesInitialize(t *testing.T) {
	var initialized bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("MCP-Protocol-Version") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := decodeCall(t, r)
		switch call.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1")
			writeJSON(t, w, map[string]any{"protocolVersion": legacyVersion, "capabilities": map[string]any{}})
		case "notifications/initialized":
			if r.Header.Get("Mcp-Session-Id") != "sess-1" {
				t.Errorf("missing session on notification")
			}
			initialized = true
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sess-1" {
				t.Errorf("missing session on tools/list")
			}
			writeJSON(t, w, map[string]any{"tools": []map[string]any{{"name": "status"}}})
		default:
			t.Errorf("unexpected method %q", call.Method)
		}
	}))
	defer srv.Close()

	c, err := New(Server{Name: "legacy", URL: srv.URL, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || !initialized {
		t.Fatalf("tools=%+v initialized=%v", tools, initialized)
	}
}

func TestSSEWithoutResponseIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: {}\n\n"))
	}))
	defer srv.Close()

	c, err := New(Server{Name: "sse", URL: srv.URL, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTools(context.Background()); err == nil {
		t.Fatalf("expected error for a stream without a response, got %v", err)
	}
}

func TestTimeoutIsEnforced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		writeJSON(t, w, map[string]any{"tools": []any{}})
	}))
	defer srv.Close()

	c, err := New(Server{Name: "slow", URL: srv.URL, Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := c.ListTools(context.Background()); err == nil {
		t.Fatal("expected timeout")
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Fatal("timeout was not enforced")
	}
}

func TestToolNameIsOpenAISafe(t *testing.T) {
	got := ToolName("my server/1", "light.turn on")
	if strings.ContainsAny(got, " ./") || len(got) > 64 {
		t.Fatalf("unsafe name %q", got)
	}
	if !strings.HasPrefix(got, "mcp__") {
		t.Fatalf("missing prefix: %q", got)
	}
}

func TestSSEResponseIsParsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := decodeCall(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		if call.Method == "tools/list" {
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\n"))
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"tools\":[{\"name\":\"ping\"}]}}\n\n", call.ID)
			return
		}
		fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"pong\"}]}}\n\n", call.ID)
	}))
	defer srv.Close()

	c, err := New(Server{Name: "sse", URL: srv.URL, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := c.ListTools(context.Background())
	if err != nil || len(tools) != 1 || tools[0].Name != "ping" {
		t.Fatalf("tools=%+v err=%v", tools, err)
	}
	text, _, err := c.CallTool(context.Background(), "ping", nil)
	if err != nil || text != "pong" {
		t.Fatalf("call=%q err=%v", text, err)
	}
}

func TestPlainErrorTriggersLegacyFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("MCP-Protocol-Version") != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"No valid session ID provided"},"id":null}`))
			return
		}
		call := decodeCall(t, r)
		switch call.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s1")
			writeJSON(t, w, map[string]any{"protocolVersion": legacyVersion})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			writeJSON(t, w, map[string]any{"tools": []any{}})
		}
	}))
	defer srv.Close()

	c, err := New(Server{Name: "legacy", URL: srv.URL, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTools(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.era != "legacy" {
		t.Fatalf("era = %q", c.era)
	}
}
