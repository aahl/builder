// Modified or added for XiaoSeek LX04, 2026-11-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// Package mcpclient is a minimal Model Context Protocol client for the
// Streamable HTTP transport. It deliberately supports only JSON responses:
// SSE streams are reported as unsupported instead of being parsed. Both
// protocol eras are handled, because servers deployed today still differ:
// the stateless per-request-metadata revision (2026-07-28) and the older
// initialize/session revision (2025-03-26 .. 2025-11-25).
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	protocolVersion   = "2026-07-28"
	legacyVersion     = "2025-06-18"
	clientName        = "lx04-agent"
	clientVersion     = "1"
	maxResponseBytes  = 1 << 20
	maxToolResultRune = 4000
	maxListPages      = 20
)

var toolNamePattern = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// Server is one configured MCP endpoint.
type Server struct {
	Name    string
	URL     string
	Headers map[string]string
	Timeout time.Duration
}

// Tool is one entry returned by tools/list.
type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Client talks to a single MCP server. The zero value is not usable; call New.
type Client struct {
	srv     Server
	http    *http.Client
	mu      sync.Mutex
	era     string // "", "modern", "legacy"
	session string
	nextID  int64
}

// New validates the endpoint and prepares an HTTP client.
func New(srv Server) (*Client, error) {
	if strings.TrimSpace(srv.URL) == "" {
		return nil, errors.New("mcp server url is empty")
	}
	if srv.Timeout <= 0 {
		srv.Timeout = 8 * time.Second
	}
	return &Client{srv: srv, http: &http.Client{Timeout: srv.Timeout}}, nil
}

// Name returns the configured server name.
func (c *Client) Name() string { return c.srv.Name }

// ListTools loads every page of tools/list.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var tools []Tool
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "tools/list", params, "")
		if err != nil {
			return nil, err
		}
		var result struct {
			Tools      []toolEntry `json:"tools"`
			NextCursor string      `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		for _, item := range result.Tools {
			if strings.TrimSpace(item.Name) == "" {
				continue
			}
			tools = append(tools, Tool{Name: item.Name, Description: item.Description, InputSchema: item.InputSchema})
		}
		if result.NextCursor == "" || result.NextCursor == cursor {
			break
		}
		cursor = result.NextCursor
	}
	return tools, nil
}

// CallTool invokes one tool and flattens its text content. The boolean reports
// whether the server marked the call as an error result.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (string, bool, error) {
	arguments := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &arguments); err != nil {
			return "", false, fmt.Errorf("tool arguments are not an object: %w", err)
		}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments}, name)
	if err != nil {
		return "", false, err
	}
	var result toolCallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", false, fmt.Errorf("tools/call: %w", err)
	}
	text := result.flatten()
	if text == "" {
		text = "工具没有返回文本内容"
	}
	return text, result.IsError, nil
}

type toolEntry struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type toolCallResult struct {
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"isError"`
}

func (r toolCallResult) flatten() string {
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if len(r.Content) > 0 && json.Unmarshal(r.Content, &parts) == nil {
		var out []string
		for _, part := range parts {
			if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
				out = append(out, part.Text)
			}
		}
		return clip(strings.Join(out, "\n"), maxToolResultRune)
	}
	var plain string
	if len(r.Content) > 0 && json.Unmarshal(r.Content, &plain) == nil {
		return clip(plain, maxToolResultRune)
	}
	return ""
}

func clip(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}

// call performs one JSON-RPC request, negotiating the protocol era on the
// first request.
func (c *Client) call(ctx context.Context, method string, params map[string]any, name string) (json.RawMessage, error) {
	c.mu.Lock()
	era := c.era
	c.mu.Unlock()

	if era == "" {
		res, _, err := c.post(ctx, true, method, params, name)
		if err == nil {
			c.setEra("modern", "")
			return res, nil
		}
		var fallback *fallbackMarker
		if !errors.As(err, &fallback) {
			return nil, err
		}
		if err := c.initLegacy(ctx); err != nil {
			return nil, err
		}
		return c.callLegacy(ctx, method, params, name)
	}
	if era == "modern" {
		res, _, err := c.post(ctx, true, method, params, name)
		return res, err
	}
	return c.callLegacy(ctx, method, params, name)
}

func (c *Client) callLegacy(ctx context.Context, method string, params map[string]any, name string) (json.RawMessage, error) {
	res, _, err := c.post(ctx, false, method, params, name)
	return res, err
}

func (c *Client) initLegacy(ctx context.Context) error {
	res, header, err := c.post(ctx, false, "initialize", map[string]any{
		"protocolVersion": legacyVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": clientName, "version": clientVersion},
	}, "")
	if err != nil {
		return err
	}
	if len(res) == 0 {
		return errors.New("initialize returned no result")
	}
	session := header.Get("Mcp-Session-Id")
	c.setEra("legacy", session)
	// Notifications are fire-and-forget; a server that rejects them must not
	// abort an otherwise usable session.
	_, _, _ = c.post(ctx, false, "notifications/initialized", map[string]any{}, "")
	return nil
}

func (c *Client) setEra(era, session string) {
	c.mu.Lock()
	c.era, c.session = era, session
	c.mu.Unlock()
}

type fallbackMarker struct{ status int }

func (f *fallbackMarker) Error() string { return fmt.Sprintf("http %d", f.status) }

type rpcFailure struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcFailure) Error() string {
	return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message)
}

type rpcEnvelope struct {
	ID     *json.RawMessage `json:"id"`
	Result json.RawMessage  `json:"result"`
	Error  *rpcFailure      `json:"error"`
}

// post sends one JSON-RPC message. modern selects the per-request-metadata
// revision (extra headers and _meta). The fallback marker is returned when a
// modern request is rejected in a way that suggests an older server.
func (c *Client) post(ctx context.Context, modern bool, method string, params map[string]any, name string) (json.RawMessage, http.Header, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	session := c.session
	c.mu.Unlock()

	body := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	isNotification := strings.HasPrefix(method, "notifications/")
	if !isNotification {
		body["id"] = id
	}
	if modern {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    protocolVersion,
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": clientName, "version": clientVersion},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.srv.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.srv.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	for k, v := range c.srv.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if modern {
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
		req.Header.Set("Mcp-Method", method)
		if name != "" {
			req.Header.Set("Mcp-Name", name)
		}
	} else if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	header := resp.Header.Clone()

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, header, nil
	}
	mediaType := resp.Header.Get("Content-Type")
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.HasPrefix(mediaType, "text/event-stream") {
		if isNotification {
			return nil, header, nil
		}
		result, err := readSSEResponse(resp.Body, id)
		return result, header, err
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, header, err
	}

	if modern && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed) {
		var probe rpcEnvelope
		if json.Unmarshal(data, &probe) == nil && probe.Error != nil {
			// Modern rejection reasons (unsupported version, header mismatch,
			// missing capability) carry a structured data field. An error without
			// one is what older session-based servers return, so fall back.
			if len(probe.Error.Data) > 0 {
				return nil, header, probe.Error
			}
		}
		return nil, header, &fallbackMarker{status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, header, fmt.Errorf("mcp http %d: %s", resp.StatusCode, clip(strings.TrimSpace(string(data)), 200))
	}

	if !strings.HasPrefix(mediaType, "application/json") {
		return nil, header, fmt.Errorf("mcp returned unsupported content type %q", mediaType)
	}

	var env rpcEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, header, fmt.Errorf("mcp response: %w", err)
	}
	if env.Error != nil {
		return nil, header, env.Error
	}
	return env.Result, header, nil
}

// ToolName builds an OpenAI-safe, collision-free function name.
func ToolName(server, tool string) string {
	name := "mcp__" + toolNamePattern.ReplaceAllString(server, "_") + "__" + toolNamePattern.ReplaceAllString(tool, "_")
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// readSSEResponse consumes a request-scoped SSE stream until the JSON-RPC
// response with the matching id arrives. Notifications and progress events on
// the same stream are ignored; the connection is closed right after the reply.
func readSSEResponse(body io.Reader, id int64) (json.RawMessage, error) {
	reader := bufio.NewReaderSize(body, 64*1024)
	var data []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			return nil, errors.New("mcp stream ended before the response")
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if len(data) > 0 {
				if result, ok := matchSSEData(strings.Join(data, "\n"), id); ok {
					return result, nil
				}
				data = data[:0]
			}
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if err != nil {
			if len(data) > 0 {
				if result, ok := matchSSEData(strings.Join(data, "\n"), id); ok {
					return result, nil
				}
			}
			return nil, errors.New("mcp stream ended before the response")
		}
	}
}

func matchSSEData(payload string, id int64) (json.RawMessage, bool) {
	var env struct {
		ID     *int64          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *rpcFailure     `json:"error"`
	}
	if json.Unmarshal([]byte(payload), &env) != nil {
		return nil, false
	}
	if env.ID == nil || *env.ID != id {
		return nil, false
	}
	if env.Error != nil {
		return nil, false
	}
	return env.Result, true
}
