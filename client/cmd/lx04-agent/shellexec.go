// Added for XiaoSeek LX04, 2026-12-19. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"xiaobot/jarvis/openai"
	"xiaobot/voiceanswer"
)

const (
	shellExecToolName  = "shell_exec"
	shellExecTimeout   = 10 * time.Second
	maxShellExecOutput = 12000
)

type shellExecRunner func(ctx context.Context, command string) (string, int, error)

func shellExecTool() voiceanswer.ExternalTool {
	return voiceanswer.ExternalTool{
		Name: shellExecToolName,
		Definition: openai.Tool{Type: "function", Function: openai.FunctionDef{
			Name:        shellExecToolName,
			Description: "在设备本地以 root 身份执行 shell 命令并返回输出（等价于 adb shell），例如用 pm list packages 查询包名，用 am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p 包名 启动应用。可以根据上一条输出继续调用本工具；每次只执行一条短命令，仅在用户明确要求时调用。涉及删除、覆盖、格式化、修改系统分区或设置、卸载应用、重启或关机、停止关键服务等危险命令时，必须先向用户提示风险并请求确认，用户明确二次确认后才能执行。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "要执行的 shell 命令，例如 pm list packages",
					},
				},
				"required":             []string{"command"},
				"additionalProperties": false,
			},
		}},
		Call: func(ctx context.Context, args json.RawMessage) (string, bool, error) {
			var input struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(args, &input) != nil || strings.TrimSpace(input.Command) == "" {
				return "缺少要执行的 command 参数。", true, nil
			}
			started := time.Now()
			text, isError := runShellExec(ctx, input.Command, runDeviceShellCommand)
			status := "ok"
			if isError {
				status = "error"
			}
			log.Printf("tool=%s ms=%d %s", shellExecToolName, time.Since(started).Milliseconds(), status)
			return text, isError, nil
		},
	}
}

func runDeviceShellCommand(ctx context.Context, command string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "/system/bin/sh", "-c", command)
	// Keep a bounded amount of output in memory; the tool result is truncated to a rune limit later.
	out := &cappedBuffer{limit: maxShellExecOutput * 4}
	cmd.Stdout = out
	cmd.Stderr = out
	// Run the shell in its own process group so a timeout also stops children that hold the output pipe.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	text := strings.TrimSpace(string(out.buf))
	if err == nil {
		return text, 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return text, exitErr.ExitCode(), nil
	}
	return text, -1, err
}

type cappedBuffer struct {
	buf   []byte
	limit int
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	if room := w.limit - len(w.buf); room > 0 {
		if len(p) > room {
			w.buf = append(w.buf, p[:room]...)
		} else {
			w.buf = append(w.buf, p...)
		}
	}
	return len(p), nil
}

func runShellExec(ctx context.Context, raw string, run shellExecRunner) (string, bool) {
	command := strings.TrimSpace(raw)
	if command == "" {
		return "缺少要执行的命令。", true
	}
	ctx, cancel := context.WithTimeout(ctx, shellExecTimeout)
	defer cancel()
	output, code, err := run(ctx, command)
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return "命令执行超时。", true
	}
	if err != nil {
		return "命令执行失败：" + err.Error(), true
	}
	output = truncateShellOutput(output)
	if code == 0 {
		if output == "" {
			return "命令执行成功（无输出）。", false
		}
		return output, false
	}
	if output == "" {
		return fmt.Sprintf("命令失败（退出码 %d），无输出。", code), true
	}
	return fmt.Sprintf("命令失败（退出码 %d）：\n%s", code, output), true
}

func truncateShellOutput(output string) string {
	runes := []rune(output)
	if len(runes) <= maxShellExecOutput {
		return output
	}
	return string(runes[:maxShellExecOutput]) + "\n…（输出已截断）"
}
