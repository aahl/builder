// Modified or added for XiaoSeek LX04, 2026-10-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package voiceanswer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"xiaobot/deepseekweb"
	"xiaobot/jarvis/openai"
)

type chatFunc func(context.Context, openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error)

func (f chatFunc) CreateChatCompletion(c context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	return f(c, r)
}

type searchFunc func(context.Context, string, string) (deepseekweb.Result, error)

func (f searchFunc) Search(c context.Context, q, o string) (deepseekweb.Result, error) {
	return f(c, q, o)
}
func TestCurrentRankingHasRealSourcesBeforeAnswer(t *testing.T) {
	searched := 0
	e := Engine{Model: "test", Now: func() time.Time { return time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC) }}
	e.Search = searchFunc(func(_ context.Context, q, o string) (deepseekweb.Result, error) {
		searched++
		if !strings.Contains(q, "2026-10") {
			t.Fatal("missing current date")
		}
		return deepseekweb.Result{Results: []deepseekweb.Source{{Title: "Benchmark", URL: "https://example.com", Summary: "verified ranking"}}}, nil
	})
	e.Chat = chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		if searched != 1 || len(r.Messages) != 4 || r.Messages[3].Role != "tool" || !strings.Contains(r.Messages[3].Content, "verified ranking") {
			t.Fatal("no verified tool evidence")
		}
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "根据榜单回答"}}}}, nil
	})
	a, err := e.Answer(context.Background(), "现在排名高的大模型", nil)
	if err != nil || len(a.Searches) != 1 || a.Text == "" {
		t.Fatal(a, err)
	}
}
func TestFailedSearchDoesNotInventCurrentAnswer(t *testing.T) {
	e := Engine{Search: searchFunc(func(context.Context, string, string) (deepseekweb.Result, error) {
		return deepseekweb.Result{}, deepseekweb.ErrSearch
	}), Chat: chatFunc(func(context.Context, openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		t.Fatal("model used without required fresh evidence")
		return nil, nil
	})}
	if _, err := e.Answer(context.Background(), "搜索最新模型排行榜", nil); err == nil {
		t.Fatal("failed search accepted")
	}
}

func TestModelCanChooseSearchWithoutFixedKeyword(t *testing.T) {
	round := 0
	searched := 0
	e := Engine{Search: searchFunc(func(context.Context, string, string) (deepseekweb.Result, error) {
		searched++
		return deepseekweb.Result{Results: []deepseekweb.Source{{Title: "Official", Summary: "evidence"}}}, nil
	})}
	e.Chat = chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		round++
		message := openai.ChatCompletionMessage{Content: "据资料回答"}
		if round == 1 {
			message.Content = ""
			message.ToolCalls = []openai.ToolCall{{ID: "call_test", Type: "function", Function: openai.FunctionCall{Name: "web_search", Arguments: `{"query":"a current product"}`}}}
		} else if r.Messages[len(r.Messages)-1].ToolCallID != "call_test" {
			t.Fatal("tool result lost its call id")
		}
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: message}}}, nil
	})
	a, err := e.Answer(context.Background(), "这个新产品有什么特点", nil)
	if err != nil || searched != 1 || round != 2 || a.Text == "" {
		t.Fatal(a, err)
	}
}

func TestStableQuestionCanSkipSearch(t *testing.T) {
	e := Engine{Search: searchFunc(func(context.Context, string, string) (deepseekweb.Result, error) {
		t.Fatal("unnecessary search")
		return deepseekweb.Result{}, nil
	}), Chat: chatFunc(func(context.Context, openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "二"}}}}, nil
	})}
	if a, err := e.Answer(context.Background(), "一加一等于几", nil); err != nil || len(a.Searches) != 0 {
		t.Fatal(a, err)
	}
}

func TestHistoryIsPrepended(t *testing.T) {
	var seen []openai.ChatCompletionMessage
	e := Engine{Model: "test", Chat: chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		seen = r.Messages
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "好"}}}}, nil
	})}
	history := []Turn{{User: "第一问", Assistant: "第一答"}}
	if _, err := e.Answer(context.Background(), "第二问", history); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 4 || seen[0].Role != "system" || seen[1].Content != "第一问" || seen[2].Content != "第一答" || seen[3].Content != "第二问" {
		t.Fatalf("bad messages: %+v", seen)
	}
}

func TestReasoningContentSurvivesToolRound(t *testing.T) {
	round := 0
	var second []openai.ChatCompletionMessage
	e := Engine{Model: "test", Search: searchFunc(func(context.Context, string, string) (deepseekweb.Result, error) {
		return deepseekweb.Result{Results: []deepseekweb.Source{{Title: "t", Summary: "s"}}}, nil
	})}
	e.Chat = chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		round++
		if round == 1 {
			return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{
				Role:             "assistant",
				Content:          "",
				ReasoningContent: "思考内容",
				ToolCalls:        []openai.ToolCall{{ID: "c1", Type: "function", Function: openai.FunctionCall{Name: "web_search", Arguments: `{"query":"x"}`}}},
			}}}}, nil
		}
		second = r.Messages
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "答"}}}}, nil
	})
	if _, err := e.Answer(context.Background(), "这个产品怎么样", nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range second {
		if m.Role == "assistant" && m.ReasoningContent == "思考内容" {
			return
		}
	}
	t.Fatalf("reasoning_content lost: %+v", second)
}

func TestExternalToolIsCalledAndResultReturned(t *testing.T) {
	calls := 0
	e := Engine{Model: "test", Now: func() time.Time { return time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC) }}
	e.Tools = []ExternalTool{{
		Name: "mcp__home__light_on",
		Definition: openai.Tool{Type: "function", Function: openai.FunctionDef{
			Name:       "mcp__home__light_on",
			Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		}},
		Call: func(_ context.Context, args json.RawMessage) (string, bool, error) {
			calls++
			if !strings.Contains(string(args), "客厅") {
				t.Fatalf("args lost: %s", args)
			}
			return "已开灯", false, nil
		},
	}}
	round := 0
	e.Chat = chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		round++
		if round == 1 {
			if len(r.Tools) == 0 || r.Tools[len(r.Tools)-1].Function.Name != "mcp__home__light_on" {
				t.Fatalf("tool not offered: %+v", r.Tools)
			}
			return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{
				Role:    "assistant",
				Content: "",
				ToolCalls: []openai.ToolCall{{ID: "c1", Type: "function", Function: openai.FunctionCall{
					Name: "mcp__home__light_on", Arguments: `{"room":"客厅"}`,
				}}},
			}}}}, nil
		}
		if len(r.Messages) == 0 || r.Messages[len(r.Messages)-1].Role != "tool" || !strings.Contains(r.Messages[len(r.Messages)-1].Content, "已开灯") {
			t.Fatal("tool result missing from messages")
		}
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "灯已经开了"}}}}, nil
	})
	got, err := e.Answer(context.Background(), "帮我开客厅的灯", nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got.Text != "灯已经开了" {
		t.Fatalf("calls=%d text=%q", calls, got.Text)
	}
}

func TestExternalToolErrorIsReportedToModel(t *testing.T) {
	e := Engine{Model: "test", Now: func() time.Time { return time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC) }}
	e.Tools = []ExternalTool{{
		Name:       "mcp__home__status",
		Definition: openai.Tool{Type: "function", Function: openai.FunctionDef{Name: "mcp__home__status"}},
		Call: func(context.Context, json.RawMessage) (string, bool, error) {
			return "", false, context.DeadlineExceeded
		},
	}}
	round := 0
	e.Chat = chatFunc(func(_ context.Context, r openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
		round++
		if round == 1 {
			return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{
				Role:      "assistant",
				ToolCalls: []openai.ToolCall{{ID: "c1", Function: openai.FunctionCall{Name: "mcp__home__status"}}},
			}}}}, nil
		}
		last := r.Messages[len(r.Messages)-1]
		if last.Role != "tool" || !strings.Contains(last.Content, "工具调用失败") {
			t.Fatalf("error not surfaced: %+v", last)
		}
		return &openai.ChatCompletionResponse{Choices: []openai.Choice{{Message: openai.ChatCompletionMessage{Content: "暂时查不到"}}}}, nil
	})
	if _, err := e.Answer(context.Background(), "客厅灯的状态如何", nil); err != nil {
		t.Fatal(err)
	}
}
