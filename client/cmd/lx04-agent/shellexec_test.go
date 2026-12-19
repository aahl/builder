// Added for XiaoSeek LX04, 2026-12-19. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestShellExecToolDefinition(t *testing.T) {
	tool := shellExecTool()
	if tool.Name != "shell_exec" {
		t.Fatalf("tool name = %q", tool.Name)
	}
	desc := tool.Definition.Function.Description
	for _, want := range []string{"危险", "提示", "二次确认"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("description missing %q: %q", want, desc)
		}
	}
	schema, ok := tool.Definition.Function.Parameters.(map[string]any)
	if !ok {
		t.Fatalf("parameters type = %T", tool.Definition.Function.Parameters)
	}
	required, _ := schema["required"].([]string)
	if len(required) != 1 || required[0] != "command" {
		t.Fatalf("required = %#v", schema["required"])
	}
	text, isError, err := tool.Call(context.Background(), json.RawMessage(`{}`))
	if err != nil || !isError || !strings.Contains(text, "command") {
		t.Fatalf("missing argument result = %q %v %v", text, isError, err)
	}
}

func TestRunShellExecSuccess(t *testing.T) {
	var got string
	run := func(_ context.Context, command string) (string, int, error) {
		got = command
		return "  package:com.qiyi.video\npackage:com.shihab.diplay\n", 0, nil
	}
	text, isError := runShellExec(context.Background(), "  pm list packages  ", run)
	if isError || !strings.Contains(text, "com.shihab.diplay") {
		t.Fatalf("result = %q %v", text, isError)
	}
	if got != "pm list packages" {
		t.Fatalf("command = %q", got)
	}
}

func TestRunShellExecFailure(t *testing.T) {
	run := func(context.Context, string) (string, int, error) {
		return "Error: Activity not started, unable to resolve Intent", 1, nil
	}
	text, isError := runShellExec(context.Background(), "am start -p com.missing.app", run)
	if !isError || !strings.Contains(text, "退出码 1") || !strings.Contains(text, "unable to resolve") {
		t.Fatalf("result = %q %v", text, isError)
	}
}

func TestRunShellExecTimeoutAndExecError(t *testing.T) {
	text, isError := runShellExec(context.Background(), "sleep 99", func(context.Context, string) (string, int, error) {
		return "", -1, context.DeadlineExceeded
	})
	if !isError || !strings.Contains(text, "超时") {
		t.Fatalf("timeout result = %q %v", text, isError)
	}
	text, isError = runShellExec(context.Background(), "ls", func(context.Context, string) (string, int, error) {
		return "", -1, errors.New("exec: sh missing")
	})
	if !isError || !strings.Contains(text, "命令执行失败") {
		t.Fatalf("exec error result = %q %v", text, isError)
	}
}

func TestCappedBufferBoundsOutput(t *testing.T) {
	buf := &cappedBuffer{limit: 8}
	n, err := buf.Write([]byte("12345"))
	if err != nil || n != 5 {
		t.Fatalf("first write = %d %v", n, err)
	}
	n, err = buf.Write([]byte("67890"))
	if err != nil || n != 5 {
		t.Fatalf("second write = %d %v", n, err)
	}
	if string(buf.buf) != "12345678" {
		t.Fatalf("buffer = %q", buf.buf)
	}
}

func TestRunShellExecTruncatesOutput(t *testing.T) {
	long := strings.Repeat("a", maxShellExecOutput+50)
	text, isError := runShellExec(context.Background(), "pm list packages", func(context.Context, string) (string, int, error) {
		return long, 0, nil
	})
	if isError || !strings.Contains(text, "输出已截断") || len([]rune(text)) > maxShellExecOutput+20 {
		t.Fatalf("truncation result len=%d error=%v", len([]rune(text)), isError)
	}
}
