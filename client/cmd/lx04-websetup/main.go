// Modified or added for XiaoSeek LX04 Web Setup. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// lx04-websetup serves a LAN-only configuration page on the speaker. It collects
// the owner's private settings, writes the same config/device-match files the CLI
// flow uses, then drives the already-tested lx04-bootstrap subprocess to perform
// Xiaomi login, exact device matching, token persistence and the optional TTS
// test. The OTP is supplied back through the page instead of an adb-pushed file.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"xiaobot"
)

//go:embed setup.html pin.html
var page embed.FS

const (
	defaultConfig = "/data/adb/lx04-deepseek/config.json"
	statusName    = "bootstrap-status.json"
	otpName       = "otp.txt"
	urlName       = "websetup.url"
	pinName       = "websetup.pin"
	logName       = "websetup.log"
	urlTimeout    = 24 * time.Hour

	sessionCookie = "lx04_setup"
	sessionMaxAge = 24 * 60 * 60
)

var (
	mu          sync.Mutex
	setupToken  string
	setupPin    string
	cfgPath     string
	devicePath  string
	appDir      string
	bootstrap   string
	urlIssuedAt time.Time
	running     bool
	runErr      string

	pinMu       sync.Mutex
	pinFailures int
	pinLockedAt time.Time
)

type setupInput struct {
	Account       string `json:"account"`
	Password      string `json:"password"`
	SerialNumber  string `json:"serial_number"`
	Mac           string `json:"mac"`
	DNS           string `json:"dns"`
	OpenAIKey     string `json:"openai_key"`
	Bot           string `json:"bot"`
	OpenAIBackend string `json:"openai_backend"`
	Prompt        string `json:"prompt"`
	UseCommand    bool   `json:"use_command"`
	Speak         bool   `json:"speak"`

	ContextMode   string `json:"context_mode"`
	ContextTurns  int    `json:"context_turns"`
	ContextTTLSec int    `json:"context_ttl_sec"`
	ThinkingMode  string `json:"thinking_mode"`

	AnswerTimeoutSec int                   `json:"answer_timeout_sec"`
	MCPServers       []mcpInput            `json:"mcp_servers"`
	Routing          xiaobot.RoutingConfig `json:"routing"`
	WakeAfterSpeech  bool                  `json:"wake_after_speech"`
	SpeechMaxChars   int                   `json:"speech_max_chars"`
}

type mcpInput struct {
	Name       string            `json:"name"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers"`
	TimeoutSec int               `json:"timeout_sec"`
	Disabled   bool              `json:"disabled"`
}

type publicMCP struct {
	Name       string            `json:"name"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers"`
	TimeoutSec int               `json:"timeout_sec"`
	Disabled   bool              `json:"disabled"`
}

const (
	maskedHeader         = "***"
	maxMCPServers        = 8
	defaultAnswerTimeout = 30
)

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// newPIN returns a six-digit numeric setup code. It is short enough to read
// from a file and type on a phone, and guessing is throttled by pinLocked.
func newPIN() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(b)%1000000), nil
}

// validDNS mirrors runtimeenv.ConfigureDNSFromEnv's literal-IP requirement so
// the browser cannot hand the bootstrap subprocess an unparsable resolver.
func validDNS(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true // bootstrap inherits the launcher's DNS setting
	}
	host, port, err := net.SplitHostPort(v)
	if err != nil || net.ParseIP(host) == nil {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".websetup.tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Chmod(path, mode)
}

// buildConfig merges the submitted form into the existing private config so
// advanced fields that the page does not expose (gpt_options, music_path, ...)
// survive a web save.
func buildConfig(in setupInput, existing *xiaobot.Config) (xiaobot.Config, error) {
	cfg := xiaobot.Config{}
	if existing != nil {
		cfg = *existing
	}
	bot := strings.TrimSpace(in.Bot)
	if bot == "" {
		bot = "deepseek-flash"
	}
	backend := strings.TrimSpace(in.OpenAIBackend)
	if backend == "" {
		backend = "https://api.deepseek.com"
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = "请用简洁自然的中文回答，适合语音朗读，通常控制在150字以内。不要编造实时天气或声称已经控制设备。"
	}
	cfg.Hardware = "LX04"
	cfg.Account = strings.TrimSpace(in.Account)
	cfg.Password = in.Password
	cfg.Bot = bot
	cfg.OpenAIKey = strings.TrimSpace(in.OpenAIKey)
	cfg.OpenAIBackend = backend
	cfg.UseCommand = in.UseCommand
	cfg.Stream = false
	cfg.Verbose = false
	cfg.Prompt = prompt
	cfg.ContextMode = in.ContextMode
	cfg.ContextTurns = in.ContextTurns
	cfg.ContextTTLSec = in.ContextTTLSec
	cfg.ThinkingMode = in.ThinkingMode

	var oldServers []xiaobot.MCPServer
	if existing != nil {
		oldServers = existing.MCPServers
	}
	servers, err := normalizeMCP(in.MCPServers, oldServers)
	if err != nil {
		return xiaobot.Config{}, err
	}
	timeout, err := normalizeAnswerTimeout(in.AnswerTimeoutSec)
	if err != nil {
		return xiaobot.Config{}, err
	}
	routing, err := validateRouting(in.Routing)
	if err != nil {
		return xiaobot.Config{}, err
	}
	cfg.MCPServers = servers
	speechChars, err := normalizeSpeechChars(in.SpeechMaxChars)
	if err != nil {
		return xiaobot.Config{}, err
	}
	cfg.AnswerTimeoutSec = timeout
	cfg.SpeechMaxChars = speechChars
	cfg.WakeAfterSpeech = in.WakeAfterSpeech
	cfg.Routing = routing
	cfg.Normalize()
	return cfg, nil
}

// statusResponse intentionally exposes only non-secret state. It never reads
// config.json or .mi.token, so credentials and signed URLs cannot leak via GET.
type statusResponse struct {
	Status          string `json:"status"`
	Detail          string `json:"detail,omitempty"`
	VerificationMsg string `json:"verification_method,omitempty"`
	ExactMatches    *int   `json:"exact_matches,omitempty"`
	DidConfigured   bool   `json:"did_configured,omitempty"`
	SpeechTestSent  bool   `json:"speech_test_sent,omitempty"`
	Running         bool   `json:"running"`
	LastError       string `json:"last_error,omitempty"`
}

func readStatus() statusResponse {
	res := statusResponse{Running: running, LastError: runErr, Status: "idle"}
	data, err := os.ReadFile(filepath.Join(appDir, statusName))
	if err != nil {
		return res
	}
	var raw map[string]interface{}
	if json.Unmarshal(data, &raw) != nil {
		return res
	}
	if v, ok := raw["status"].(string); ok {
		res.Status = v
	}
	if v, ok := raw["verification_method"].(string); ok {
		res.VerificationMsg = v
	}
	if v, ok := raw["exact_matches"].(float64); ok {
		n := int(v)
		res.ExactMatches = &n
	}
	if v, ok := raw["did_configured"].(bool); ok {
		res.DidConfigured = v
	}
	if v, ok := raw["speech_test_sent"].(bool); ok {
		res.SpeechTestSent = v
	}
	if v, ok := raw["error"].(string); ok && v != "" {
		res.Detail = v
	}
	if v, ok := raw["login_code"].(float64); ok {
		res.Detail = fmt.Sprintf("Xiaomi login rejected (code %d)", int(v))
	}
	return res
}

func authorized(r *http.Request) bool {
	token := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		token = c.Value
	}
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	if token == "" && r.Method == http.MethodPost {
		var body struct {
			Token string `json:"token"`
		}
		data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if json.Unmarshal(data, &body) == nil {
			token = body.Token
			// Restore a body for handlers that still need the JSON payload.
			r.Body = io.NopCloser(strings.NewReader(string(data)))
		}
	}
	valid := token != "" && subtleEqual(token, setupToken)
	mu.Lock()
	stale := !urlIssuedAt.IsZero() && time.Since(urlIssuedAt) > urlTimeout
	mu.Unlock()
	return valid && !stale
}

// subtleEqual avoids timing leaks on the setup token without adding a dependency.
func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func handlePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !authorized(r) {
		servePage(w, "pin.html")
		return
	}
	if token := r.URL.Query().Get("token"); token != "" {
		// Move the one-time token into an HttpOnly cookie and clean the URL.
		setSession(w, token)
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	servePage(w, "setup.html")
}

func servePage(w http.ResponseWriter, name string) {
	content, err := fs.ReadFile(page, name)
	if err != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(content)
}

func setSession(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// pinLocked reports whether wrong PIN attempts should be refused for now. A
// six-digit PIN is short, so the page must not allow fast guessing.
func pinLocked() bool {
	pinMu.Lock()
	defer pinMu.Unlock()
	return time.Since(pinLockedAt) < time.Minute
}

func pinFailed() {
	pinMu.Lock()
	defer pinMu.Unlock()
	pinFailures++
	if pinFailures >= 5 {
		pinFailures = 0
		pinLockedAt = time.Now()
	}
}

func pinAccepted() {
	pinMu.Lock()
	pinFailures = 0
	pinLockedAt = time.Time{}
	pinMu.Unlock()
}

func handlePIN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if pinLocked() {
		http.Error(w, "尝试次数过多，请 1 分钟后再试", http.StatusTooManyRequests)
		return
	}
	if !subtleEqual(strings.TrimSpace(in.PIN), setupPin) {
		pinFailed()
		http.Error(w, "配置码不正确", http.StatusUnauthorized)
		return
	}
	pinAccepted()
	setSession(w, setupToken)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func handleSpeak(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if pinLocked() {
		http.Error(w, "尝试次数过多，请稍后再试", http.StatusTooManyRequests)
		return
	}
	if err := speakPIN(setupPin); err != nil {
		log.Printf("speak pin failed: %v", err)
		http.Error(w, "播放失败："+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "played"})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(readStatus())
}

type deviceMatch struct {
	SerialNumber string `json:"serial_number"`
	Mac          string `json:"mac"`
}

type publicConfig struct {
	Configured    bool   `json:"configured"`
	Account       string `json:"account"`
	SerialNumber  string `json:"serial_number"`
	Mac           string `json:"mac"`
	DNS           string `json:"dns"`
	Bot           string `json:"bot"`
	OpenAIBackend string `json:"openai_backend"`
	Prompt        string `json:"prompt"`
	ContextMode   string `json:"context_mode"`
	ContextTurns  int    `json:"context_turns"`
	ContextTTLSec int    `json:"context_ttl_sec"`
	ThinkingMode  string `json:"thinking_mode"`

	AnswerTimeoutSec int                   `json:"answer_timeout_sec"`
	MCPServers       []publicMCP           `json:"mcp_servers"`
	Routing          xiaobot.RoutingConfig `json:"routing"`
	WakeAfterSpeech  bool                  `json:"wake_after_speech"`
	SpeechMaxChars   int                   `json:"speech_max_chars"`
}

func loadDeviceMatch() deviceMatch {
	var dm deviceMatch
	if data, err := os.ReadFile(devicePath); err == nil {
		_ = json.Unmarshal(data, &dm)
	}
	return dm
}

func loadDNS() string {
	data, err := os.ReadFile(filepath.Join(appDir, "dns-server.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func buildPublicConfig(cfg *xiaobot.Config, dm deviceMatch, dns string) publicConfig {
	out := publicConfig{
		SerialNumber:  dm.SerialNumber,
		Mac:           dm.Mac,
		DNS:           dns,
		Bot:           "deepseek-flash",
		OpenAIBackend: "https://api.deepseek.com",
		ContextMode:   "session",
		ContextTurns:  20,
		ThinkingMode:  "off",
	}
	if cfg == nil {
		return out
	}
	out.Configured = true
	out.Account = cfg.Account
	out.Bot = cfg.Bot
	out.OpenAIBackend = cfg.OpenAIBackend
	out.Prompt = cfg.Prompt
	out.ContextMode = cfg.ContextMode
	out.ContextTurns = cfg.ContextTurns
	out.ContextTTLSec = cfg.ContextTTLSec
	out.ThinkingMode = cfg.ThinkingMode
	out.AnswerTimeoutSec = cfg.AnswerTimeoutSec
	out.MCPServers = maskMCP(cfg.MCPServers)
	out.WakeAfterSpeech = cfg.WakeAfterSpeech
	out.SpeechMaxChars = cfg.SpeechMaxChars
	out.Routing = cfg.Routing
	if out.Routing.Mode == "" {
		out.Routing.Mode = "auto"
	}
	return out
}

func handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cfg, _ := xiaobot.NewConfigFromFile(cfgPath)
	out := buildPublicConfig(cfg, loadDeviceMatch(), loadDNS())
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

func normalizeAnswerTimeout(v int) (int, error) {
	if v == 0 {
		return defaultAnswerTimeout, nil
	}
	if v < 10 || v > 120 {
		return 0, fmt.Errorf("回答超时必须在 10–120 秒之间")
	}
	return v, nil
}

func normalizeSpeechChars(v int) (int, error) {
	if v == 0 {
		return 240, nil
	}
	if v < 20 || v > 2000 {
		return 0, fmt.Errorf("朗读字数上限必须在 20–2000 之间")
	}
	return v, nil
}

func validateRouting(in xiaobot.RoutingConfig) (xiaobot.RoutingConfig, error) {
	switch strings.ToLower(strings.TrimSpace(in.Mode)) {
	case "", "auto":
		in.Mode = ""
	case "agent":
		in.Mode = "agent"
	case "native":
		in.Mode = "native"
	default:
		return xiaobot.RoutingConfig{}, fmt.Errorf("路由模式无效")
	}
	in.ExtraNative = cleanKeywords(in.ExtraNative)
	in.ExtraAgent = cleanKeywords(in.ExtraAgent)
	in.DisableNative = cleanKeywords(in.DisableNative)
	return in, nil
}

func cleanKeywords(in []string) []string {
	var out []string
	for _, word := range in {
		word = strings.TrimSpace(word)
		if word != "" {
			out = append(out, word)
		}
	}
	return out
}

// normalizeMCP validates the server list and restores masked header values from
// the existing config, so the page never has to echo credentials back.
func normalizeMCP(in []mcpInput, existing []xiaobot.MCPServer) ([]xiaobot.MCPServer, error) {
	if len(in) > maxMCPServers {
		return nil, fmt.Errorf("MCP 服务器最多 %d 个", maxMCPServers)
	}
	previous := make(map[string]xiaobot.MCPServer, len(existing))
	for _, srv := range existing {
		previous[srv.Name] = srv
	}
	out := make([]xiaobot.MCPServer, 0, len(in))
	seen := map[string]bool{}
	for _, srv := range in {
		raw := strings.TrimSpace(srv.URL)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("MCP 地址无效：%s", raw)
		}
		name := strings.TrimSpace(srv.Name)
		if name == "" {
			name = parsed.Hostname()
		}
		if seen[name] {
			return nil, fmt.Errorf("MCP 名称重复：%s", name)
		}
		seen[name] = true
		timeout := srv.TimeoutSec
		if timeout == 0 {
			timeout = 8
		}
		if timeout < 1 || timeout > 60 {
			return nil, fmt.Errorf("MCP 超时必须是 1–60 秒")
		}
		headers := map[string]string{}
		for key, value := range srv.Headers {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			value = strings.TrimSpace(value)
			if value == maskedHeader {
				value = previous[name].Headers[key]
			}
			if value == "" || value == maskedHeader {
				continue
			}
			headers[key] = value
		}
		if len(headers) == 0 {
			headers = nil
		}
		out = append(out, xiaobot.MCPServer{Name: name, URL: raw, Headers: headers, TimeoutSec: timeout, Disabled: srv.Disabled})
	}
	return out, nil
}

func maskMCP(in []xiaobot.MCPServer) []publicMCP {
	if len(in) == 0 {
		return nil
	}
	out := make([]publicMCP, 0, len(in))
	for _, srv := range in {
		headers := map[string]string{}
		for key, value := range srv.Headers {
			if strings.TrimSpace(value) != "" {
				headers[key] = maskedHeader
			}
		}
		if len(headers) == 0 {
			headers = nil
		}
		out = append(out, publicMCP{Name: srv.Name, URL: srv.URL, Headers: headers, TimeoutSec: srv.TimeoutSec, Disabled: srv.Disabled})
	}
	return out
}

func validateRuntime(mode string, turns, ttl int, thinking string) (string, int, int, string, error) {
	switch mode {
	case "":
		mode = "session"
	case "off", "session", "speaker":
	default:
		return "", 0, 0, "", fmt.Errorf("上下文模式无效")
	}
	if turns == 0 {
		turns = 20
	}
	if turns < 1 || turns > 200 {
		return "", 0, 0, "", fmt.Errorf("保留轮数必须在 1–200 之间")
	}
	if ttl < 0 {
		return "", 0, 0, "", fmt.Errorf("空闲超时不能为负数")
	}
	switch thinking {
	case "":
		thinking = "off"
	case "off", "low", "high", "max":
	default:
		return "", 0, 0, "", fmt.Errorf("思考模式无效")
	}
	return mode, turns, ttl, thinking, nil
}

type runtimeInput struct {
	ContextMode   string `json:"context_mode"`
	ContextTurns  int    `json:"context_turns"`
	ContextTTLSec int    `json:"context_ttl_sec"`
	ThinkingMode  string `json:"thinking_mode"`

	AnswerTimeoutSec int                   `json:"answer_timeout_sec"`
	MCPServers       []mcpInput            `json:"mcp_servers"`
	Routing          xiaobot.RoutingConfig `json:"routing"`
	WakeAfterSpeech  bool                  `json:"wake_after_speech"`
	SpeechMaxChars   int                   `json:"speech_max_chars"`
}

func applyRuntime(cfg *xiaobot.Config, in runtimeInput) (xiaobot.Config, error) {
	if cfg == nil {
		return xiaobot.Config{}, fmt.Errorf("尚未完成账号配置")
	}
	mode, turns, ttl, thinking, err := validateRuntime(in.ContextMode, in.ContextTurns, in.ContextTTLSec, in.ThinkingMode)
	if err != nil {
		return xiaobot.Config{}, err
	}
	servers, err := normalizeMCP(in.MCPServers, cfg.MCPServers)
	if err != nil {
		return xiaobot.Config{}, err
	}
	answerTimeout, err := normalizeAnswerTimeout(in.AnswerTimeoutSec)
	if err != nil {
		return xiaobot.Config{}, err
	}
	out := *cfg
	out.ContextMode = mode
	out.ContextTurns = turns
	out.ContextTTLSec = ttl
	out.ThinkingMode = thinking
	routing, err := validateRouting(in.Routing)
	if err != nil {
		return xiaobot.Config{}, err
	}
	out.MCPServers = servers
	speechChars, err := normalizeSpeechChars(in.SpeechMaxChars)
	if err != nil {
		return xiaobot.Config{}, err
	}
	out.AnswerTimeoutSec = answerTimeout
	out.SpeechMaxChars = speechChars
	out.WakeAfterSpeech = in.WakeAfterSpeech
	out.Routing = routing
	out.Normalize()
	return out, nil
}

func handleRuntime(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var in runtimeInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	mu.Lock()
	busy := running
	mu.Unlock()
	if busy {
		http.Error(w, "已有配置流程正在运行", http.StatusConflict)
		return
	}
	var existing *xiaobot.Config
	if current, err := xiaobot.NewConfigFromFile(cfgPath); err == nil {
		existing = current
	}
	cfg, err := applyRuntime(existing, in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	if err := atomicWrite(cfgPath, append(data, '\n'), 0600); err != nil {
		http.Error(w, "配置写入失败", http.StatusInternalServerError)
		return
	}
	pid, restarted := restartAgent(appDir)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":           "saved",
		"agent_restarted":  restarted,
		"agent_pid":        pid,
		"restart_required": !restarted,
	})
}

func handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var in setupInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.Account) == "" || in.Password == "" {
		http.Error(w, "小米账号和密码不能为空", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.SerialNumber) == "" && strings.TrimSpace(in.Mac) == "" {
		http.Error(w, "序列号和 MAC 至少填写一项", http.StatusBadRequest)
		return
	}
	if !validDNS(in.DNS) {
		http.Error(w, "DNS 必须是 IP:端口，例如 192.168.1.1:53", http.StatusBadRequest)
		return
	}
	mode, turns, ttl, thinking, err := validateRuntime(in.ContextMode, in.ContextTurns, in.ContextTTLSec, in.ThinkingMode)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in.ContextMode, in.ContextTurns, in.ContextTTLSec, in.ThinkingMode = mode, turns, ttl, thinking

	mu.Lock()
	if running {
		mu.Unlock()
		http.Error(w, "已有配置流程正在运行", http.StatusConflict)
		return
	}
	running = true
	runErr = ""
	mu.Unlock()

	var existing *xiaobot.Config
	if current, err := xiaobot.NewConfigFromFile(cfgPath); err == nil {
		existing = current
	}
	cfg, err := buildConfig(in, existing)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cfgData, _ := json.MarshalIndent(cfg, "", "  ")
	deviceData, _ := json.MarshalIndent(map[string]string{
		"serial_number": strings.TrimSpace(in.SerialNumber),
		"mac":           strings.TrimSpace(in.Mac),
	}, "", "  ")

	// Clear stale state before launching the bootstrap subprocess.
	for _, name := range []string{otpName, statusName, "otp-session.json", "login-verification.json"} {
		_ = os.Remove(filepath.Join(appDir, name))
	}
	if err := atomicWrite(cfgPath, append(cfgData, '\n'), 0600); err != nil {
		mu.Lock()
		running, runErr = false, "config write failed"
		mu.Unlock()
		http.Error(w, "配置写入失败", http.StatusInternalServerError)
		return
	}
	if err := atomicWrite(devicePath, append(deviceData, '\n'), 0600); err != nil {
		mu.Lock()
		running, runErr = false, "device-match write failed"
		mu.Unlock()
		http.Error(w, "设备匹配文件写入失败", http.StatusInternalServerError)
		return
	}

	args := []string{"-config", cfgPath, "-device-file", devicePath}
	if in.Speak {
		args = append(args, "-speak")
	}
	cmd := exec.Command(bootstrap, args...)
	cmd.Env = append(os.Environ(),
		"HOME="+appDir,
		"SSL_CERT_DIR=/system/etc/security/cacerts",
		"XIAOBOT_DNS_SERVER="+strings.TrimSpace(in.DNS),
	)
	cmd.Dir = appDir
	logFile, err := os.OpenFile(filepath.Join(appDir, logName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		mu.Lock()
		running, runErr = false, "log open failed"
		mu.Unlock()
		http.Error(w, "日志打开失败", http.StatusInternalServerError)
		return
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	go func() {
		defer logFile.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Run() }()
		select {
		case err := <-done:
			mu.Lock()
			running = false
			if err != nil && runErr == "" {
				runErr = "bootstrap exited with error"
			}
			mu.Unlock()
		case <-time.After(15 * time.Minute):
			_ = cmd.Process.Kill()
			mu.Lock()
			running, runErr = false, "bootstrap timed out"
			mu.Unlock()
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

func handleOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token string `json:"token"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(body.Code)
	if code == "" {
		http.Error(w, "验证码不能为空", http.StatusBadRequest)
		return
	}
	path := filepath.Join(appDir, otpName)
	if err := atomicWrite(path, []byte(code+"\n"), 0600); err != nil {
		http.Error(w, "验证码写入失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "otp_accepted"})
}

func withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func router() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/", handlePage)
	mux.HandleFunc("/api/pin", handlePIN)
	mux.HandleFunc("/api/speak", handleSpeak)
	mux.HandleFunc("/api/status", withAuth(handleStatus))
	mux.HandleFunc("/api/config", withAuth(handleConfig))
	mux.HandleFunc("/api/runtime", withAuth(handleRuntime))
	mux.HandleFunc("/api/setup", withAuth(handleSetup))
	mux.HandleFunc("/api/otp", withAuth(handleOTP))
	return mux
}

func main() {
	// Go's TLS stack does not pick up Android's trust store on its own, and the
	// PIN playback needs HTTPS to the TTS endpoint.
	if os.Getenv("SSL_CERT_DIR") == "" {
		if _, err := os.Stat("/system/etc/security/cacerts"); err == nil {
			_ = os.Setenv("SSL_CERT_DIR", "/system/etc/security/cacerts")
		}
	}

	configFlag := flag.String("config", defaultConfig, "private config file")
	deviceFlag := flag.String("device-file", "", "private JSON with serial_number and/or mac")
	listen := flag.String("listen", "0.0.0.0:9997", "listen address for the setup page")
	bootstrapFlag := flag.String("bootstrap", "", "path to lx04-bootstrap binary")
	flag.Parse()

	cfgPath = *configFlag
	appDir = filepath.Dir(cfgPath)
	devicePath = *deviceFlag
	if devicePath == "" {
		devicePath = filepath.Join(appDir, "device-match.json")
	}
	bootstrap = *bootstrapFlag
	if bootstrap == "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal("cannot resolve executable directory")
		}
		bootstrap = filepath.Join(filepath.Dir(exe), "lx04-bootstrap")
	}
	if _, err := os.Stat(bootstrap); err != nil {
		log.Fatalf("bootstrap binary unavailable: %v", err)
	}

	token, err := newToken()
	if err != nil {
		log.Fatal("cannot generate setup token")
	}
	setupToken = token
	urlIssuedAt = time.Now()

	pin, err := newPIN()
	if err != nil {
		log.Fatal("cannot generate setup pin")
	}
	setupPin = pin
	if err := atomicWrite(filepath.Join(appDir, pinName), []byte(pin+"\n"), 0600); err != nil {
		log.Fatalf("cannot write %s: %v", pinName, err)
	}

	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatal("-listen must be host:port")
	}
	if host == "" || host == "0.0.0.0" {
		host = "<SPEAKER_IP>"
	}
	url := fmt.Sprintf("http://%s:%s/?token=%s", host, port, token)
	if err := atomicWrite(filepath.Join(appDir, urlName), []byte(url+"\n"), 0600); err != nil {
		log.Fatalf("cannot write %s: %v", urlName, err)
	}
	log.Printf("web setup ready: %s; the setup code is in %s", urlName, pinName)

	server := &http.Server{
		Addr:              *listen,
		Handler:           router(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	log.Fatal(server.ListenAndServe())
}
