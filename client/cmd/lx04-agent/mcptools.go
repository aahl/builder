// Modified or added for XiaoSeek LX04, 2026-11-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"xiaobot"
	"xiaobot/jarvis/openai"
	"xiaobot/mcpclient"
	"xiaobot/voiceanswer"
)

const maxToolDescriptionRune = 600

// loadMCPTools connects to every enabled MCP server once at startup and turns
// its tools into functions for the model. A server that fails to answer is
// skipped with a log line; it never blocks voice answering.
func loadMCPTools(cfg *xiaobot.Config) []voiceanswer.ExternalTool {
	var tools []voiceanswer.ExternalTool
	for _, srv := range cfg.MCPServers {
		if srv.Disabled {
			continue
		}
		timeout := time.Duration(srv.TimeoutSec) * time.Second
		client, err := mcpclient.New(mcpclient.Server{Name: srv.Name, URL: srv.URL, Headers: srv.Headers, Timeout: timeout})
		if err != nil {
			log.Printf("mcp=%s unusable: %v", srv.Name, err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		list, err := client.ListTools(ctx)
		cancel()
		if err != nil {
			log.Printf("mcp=%s unavailable: %v", srv.Name, err)
			continue
		}
		for _, item := range list {
			name := mcpclient.ToolName(srv.Name, item.Name)
			definition := openai.Tool{Type: "function", Function: openai.FunctionDef{
				Name:        name,
				Description: describeTool(srv.Name, item),
				Parameters:  toolSchema(item.InputSchema),
			}}
			toolName := item.Name
			tools = append(tools, voiceanswer.ExternalTool{
				Name:       name,
				Definition: definition,
				Call: func(ctx context.Context, args json.RawMessage) (string, bool, error) {
					started := time.Now()
					text, isError, err := client.CallTool(ctx, toolName, args)
					status := "ok"
					if err != nil {
						status = "error"
					}
					log.Printf("mcp=%s tool=%s ms=%d %s", srv.Name, toolName, time.Since(started).Milliseconds(), status)
					return text, isError, err
				},
			})
		}
		log.Printf("mcp=%s tools=%d", srv.Name, len(list))
	}
	return tools
}

func describeTool(server string, tool mcpclient.Tool) string {
	description := strings.TrimSpace(tool.Description)
	if description == "" {
		description = tool.Name
	}
	description = "[" + server + "] " + description
	runes := []rune(description)
	if len(runes) > maxToolDescriptionRune {
		description = string(runes[:maxToolDescriptionRune]) + "…"
	}
	return description
}

// toolSchema passes the server's JSON Schema through, falling back to an empty
// object schema when the server omits or breaks it.
func toolSchema(raw json.RawMessage) map[string]any {
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	if len(raw) == 0 {
		return schema
	}
	var decoded map[string]any
	if json.Unmarshal(raw, &decoded) != nil || decoded == nil {
		return schema
	}
	if _, ok := decoded["type"]; !ok {
		decoded["type"] = "object"
	}
	return decoded
}
