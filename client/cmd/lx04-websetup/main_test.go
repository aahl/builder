// Modified or added for XiaoSeek LX04 Web Setup. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xiaobot"
)

func TestValidDNS(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"192.168.1.1:53", true},
		{"192.168.1.1", false},
		{"example.com:53", false},
		{"192.168.1.1:0", false},
		{"192.168.1.1:70000", false},
	}
	for _, c := range cases {
		if got := validDNS(c.in); got != c.want {
			t.Errorf("validDNS(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestSubtleEqual(t *testing.T) {
	if !subtleEqual("abc123", "abc123") {
		t.Fatal("equal tokens must match")
	}
	if subtleEqual("abc123", "abc124") || subtleEqual("abc", "abcd") {
		t.Fatal("different tokens must not match")
	}
}

func TestBuildConfigDefaults(t *testing.T) {
	cfg, err := buildConfig(setupInput{Account: " u ", Password: "p", OpenAIKey: "k"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hardware != "LX04" {
		t.Fatalf("hardware = %q", cfg.Hardware)
	}
	if cfg.Account != "u" || cfg.Password != "p" {
		t.Fatalf("credentials not preserved: %+v", cfg)
	}
	if cfg.Bot != "deepseek-flash" || cfg.OpenAIBackend != "https://api.deepseek.com" {
		t.Fatalf("bad defaults: %+v", cfg)
	}
	if cfg.ContextMode != "session" || cfg.ContextTurns != 20 || cfg.ContextTTLSec != 0 || cfg.ThinkingMode != "off" {
		t.Fatalf("bad defaults: %+v", cfg)
	}
}

func TestBuildConfigPreservesAdvancedFields(t *testing.T) {
	existing := &xiaobot.Config{
		GPTOptions: map[string]interface{}{"top_p": 0.9},
		MusicPath:  "/music",
	}
	cfg, err := buildConfig(setupInput{Account: "a", Password: "p", ContextMode: "off", ThinkingMode: "max"}, existing)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GPTOptions["top_p"] != 0.9 || cfg.MusicPath != "/music" {
		t.Fatalf("advanced fields lost: %+v", cfg)
	}
	if cfg.ContextMode != "off" || cfg.ThinkingMode != "max" {
		t.Fatalf("form fields not applied: %+v", cfg)
	}
}

func TestReadStatusFromBootstrapFile(t *testing.T) {
	dir := t.TempDir()
	oldDir := appDir
	appDir = dir
	defer func() { appDir = oldDir }()

	data, _ := json.Marshal(map[string]interface{}{
		"status":              "verification_required",
		"verification_method": "Phone",
		"exact_matches":       2,
		"did_configured":      false,
	})
	if err := os.WriteFile(filepath.Join(dir, statusName), data, 0600); err != nil {
		t.Fatal(err)
	}
	got := readStatus()
	if got.Status != "verification_required" || got.VerificationMsg != "Phone" {
		t.Fatalf("bad status: %+v", got)
	}
	if got.ExactMatches == nil || *got.ExactMatches != 2 {
		t.Fatalf("bad exact_matches: %+v", got)
	}
}

func TestReadStatusNeverReadsSecrets(t *testing.T) {
	dir := t.TempDir()
	oldDir := appDir
	appDir = dir
	defer func() { appDir = oldDir }()

	// Only a status file exists; config.json and .mi.token are absent.
	data, _ := json.Marshal(map[string]interface{}{"status": "ready", "did_configured": true})
	_ = os.WriteFile(filepath.Join(dir, statusName), data, 0600)
	got := readStatus()
	if !got.DidConfigured || got.Status != "ready" {
		t.Fatalf("bad status: %+v", got)
	}
	if strings.Contains(got.Detail, "sk-") {
		t.Fatal("status leaked a secret")
	}
}

func TestPageUsesCookieInsteadOfEmbeddedToken(t *testing.T) {
	content, err := fsReadPage()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "__WEBSETUP_TOKEN__") {
		t.Fatal("page must not embed the setup token")
	}
	if _, err := page.ReadFile("pin.html"); err != nil {
		t.Fatalf("pin page missing: %v", err)
	}
}

// fsReadPage is a tiny wrapper so the test reads the same embedded source as
// handlePage without depending on an http.Request.
func fsReadPage() (string, error) {
	b, err := page.ReadFile("setup.html")
	return string(b), err
}

func TestBuildPublicConfigOmitsSecrets(t *testing.T) {
	cfg := &xiaobot.Config{
		Account:       "acc",
		Password:      "secret-pass",
		OpenAIKey:     "secret-key",
		Bot:           "deepseek-flash",
		ContextMode:   "session",
		ContextTurns:  20,
		ContextTTLSec: 0,
		ThinkingMode:  "off",
	}
	out := buildPublicConfig(cfg, deviceMatch{SerialNumber: "sn", Mac: "mac"}, "1.1.1.1:53")
	data, _ := json.Marshal(out)
	body := string(data)
	if strings.Contains(body, "secret-pass") || strings.Contains(body, "secret-key") {
		t.Fatal("public config leaked a secret")
	}
	if !out.Configured || out.SerialNumber != "sn" || out.DNS != "1.1.1.1:53" {
		t.Fatalf("bad public config: %+v", out)
	}
}

func TestValidateRuntime(t *testing.T) {
	if _, turns, _, _, err := validateRuntime("", 0, 0, ""); err != nil || turns != 20 {
		t.Fatalf("defaults rejected: %v turns=%d", err, turns)
	}
	for _, tc := range []struct {
		mode   string
		turns  int
		ttl    int
		think  string
		failed bool
	}{
		{"bogus", 20, 0, "off", true},
		{"session", 201, 0, "off", true},
		{"session", 20, -1, "off", true},
		{"session", 20, 0, "bogus", true},
		{"speaker", 1, 1800, "max", false},
		{"session", 20, 86400, "off", false},
	} {
		_, _, _, _, err := validateRuntime(tc.mode, tc.turns, tc.ttl, tc.think)
		if (err != nil) != tc.failed {
			t.Fatalf("validateRuntime(%+v) = %v", tc, err)
		}
	}
}

func TestApplyRuntimePreservesFields(t *testing.T) {
	existing := &xiaobot.Config{Account: "a", Password: "p", Bot: "m", ContextMode: "off", ContextTurns: 5, ThinkingMode: "off"}
	got, err := applyRuntime(existing, runtimeInput{ContextMode: "session", ContextTurns: 30, ContextTTLSec: 60, ThinkingMode: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Account != "a" || got.Password != "p" || got.Bot != "m" {
		t.Fatalf("existing fields lost: %+v", got)
	}
	if got.ContextMode != "session" || got.ContextTurns != 30 || got.ContextTTLSec != 60 || got.ThinkingMode != "high" {
		t.Fatalf("runtime fields not applied: %+v", got)
	}
	if _, err := applyRuntime(nil, runtimeInput{}); err == nil {
		t.Fatal("missing config accepted")
	}
}

func TestNewPIN(t *testing.T) {
	for i := 0; i < 50; i++ {
		pin, err := newPIN()
		if err != nil {
			t.Fatal(err)
		}
		if len(pin) != 6 {
			t.Fatalf("bad pin %q", pin)
		}
		for _, r := range pin {
			if r < '0' || r > '9' {
				t.Fatalf("bad pin %q", pin)
			}
		}
	}
}

func TestPinSpeechText(t *testing.T) {
	if got := pinSpeechText("314159"); got != "配置码 三 一 四 一 五 九" {
		t.Fatalf("got %q", got)
	}
}

func TestTTSURLEscapesText(t *testing.T) {
	raw := ttsURL(pinSpeechText("314159"))
	if !strings.HasPrefix(raw, ttsEndpoint+"?") {
		t.Fatalf("bad url %q", raw)
	}
	for _, want := range []string{"lan=zh", "spd=3", "source=web"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %s in %q", want, raw)
		}
	}
	if strings.ContainsAny(raw, " \"") {
		t.Fatalf("text not escaped: %q", raw)
	}
}

func TestHandlePageServesPINPageWithoutSession(t *testing.T) {
	setupToken, setupPin = "tok", "123456"
	urlIssuedAt = time.Now()
	rec := httptest.NewRecorder()
	handlePage(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "输入配置码") {
		t.Fatalf("expected pin page, got %d", rec.Code)
	}
}

func TestHandlePageExchangesTokenForCookie(t *testing.T) {
	setupToken, setupPin = "tok", "123456"
	urlIssuedAt = time.Now()
	rec := httptest.NewRecorder()
	handlePage(rec, httptest.NewRequest(http.MethodGet, "/?token=tok", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected redirect, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Value != "tok" || !cookies[0].HttpOnly {
		t.Fatalf("bad cookie: %+v", cookies)
	}
}

func TestHandlePIN(t *testing.T) {
	setupToken, setupPin = "tok", "123456"
	urlIssuedAt = time.Now()
	pinMu.Lock()
	pinFailures, pinLockedAt = 0, time.Time{}
	pinMu.Unlock()

	rec := httptest.NewRecorder()
	handlePIN(rec, httptest.NewRequest(http.MethodPost, "/api/pin", strings.NewReader(`{"pin":"000000"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong pin should be rejected, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	handlePIN(rec, httptest.NewRequest(http.MethodPost, "/api/pin", strings.NewReader(`{"pin":"123456"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("correct pin rejected, got %d", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) == 0 || cookies[0].Name != sessionCookie {
		t.Fatalf("session cookie missing: %+v", cookies)
	}

	pinMu.Lock()
	pinFailures, pinLockedAt = 4, time.Time{}
	pinMu.Unlock()
	rec = httptest.NewRecorder()
	handlePIN(rec, httptest.NewRequest(http.MethodPost, "/api/pin", strings.NewReader(`{"pin":"000000"}`)))
	rec = httptest.NewRecorder()
	handlePIN(rec, httptest.NewRequest(http.MethodPost, "/api/pin", strings.NewReader(`{"pin":"123456"}`)))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected lockout, got %d", rec.Code)
	}
	pinMu.Lock()
	pinFailures, pinLockedAt = 0, time.Time{}
	pinMu.Unlock()
}

func TestNormalizeMCPMasksAndRestoresHeaders(t *testing.T) {
	existing := []xiaobot.MCPServer{{Name: "home", URL: "https://a/mcp", Headers: map[string]string{"Authorization": "Bearer old"}, TimeoutSec: 8}}
	got, err := normalizeMCP([]mcpInput{{
		Name: "home", URL: "https://a/mcp",
		Headers:    map[string]string{"Authorization": maskedHeader, "X-Trace": "1"},
		TimeoutSec: 8,
	}}, existing)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Headers["Authorization"] != "Bearer old" || got[0].Headers["X-Trace"] != "1" {
		t.Fatalf("headers not restored: %+v", got)
	}
	if masked := maskMCP(got); masked[0].Headers["Authorization"] != maskedHeader || masked[0].Headers["X-Trace"] != maskedHeader {
		t.Fatalf("mask failed: %+v", masked)
	}
}

func TestNormalizeMCPRejectsBadInput(t *testing.T) {
	cases := [][]mcpInput{
		{{Name: "a", URL: "ftp://example.com"}},
		{{Name: "a", URL: "https://example.com", TimeoutSec: 90}},
		{{Name: "a", URL: "https://a"}, {Name: "a", URL: "https://b"}},
	}
	for _, in := range cases {
		if _, err := normalizeMCP(in, nil); err == nil {
			t.Fatalf("accepted invalid input: %+v", in)
		}
	}
	got, err := normalizeMCP([]mcpInput{{URL: "https://mcp.example.com/x"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Name != "mcp.example.com" || got[0].TimeoutSec != 8 {
		t.Fatalf("defaults not applied: %+v", got)
	}
}

func TestBuildConfigCarriesMCPAndTimeout(t *testing.T) {
	cfg, err := buildConfig(setupInput{
		Account: "a", Password: "p",
		AnswerTimeoutSec: 45,
		MCPServers:       []mcpInput{{Name: "home", URL: "https://example.com/mcp", TimeoutSec: 5}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnswerTimeoutSec != 45 || len(cfg.MCPServers) != 1 || cfg.MCPServers[0].Name != "home" {
		t.Fatalf("config lost mcp fields: %+v", cfg)
	}
	if _, err := buildConfig(setupInput{Account: "a", Password: "p", AnswerTimeoutSec: 5}, nil); err == nil {
		t.Fatal("bad timeout accepted")
	}
}

func TestValidateRouting(t *testing.T) {
	got, err := validateRouting(xiaobot.RoutingConfig{Mode: "Agent", ExtraAgent: []string{" 打开 ", ""}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "agent" || len(got.ExtraAgent) != 1 || got.ExtraAgent[0] != "打开" {
		t.Fatalf("routing not normalized: %+v", got)
	}
	if _, err := validateRouting(xiaobot.RoutingConfig{Mode: "bogus"}); err == nil {
		t.Fatal("invalid mode accepted")
	}
	auto, err := validateRouting(xiaobot.RoutingConfig{Mode: "auto"})
	if err != nil || auto.Mode != "" {
		t.Fatalf("auto should clear mode: %+v %v", auto, err)
	}
}

func TestWakeAfterSpeechRoundTrip(t *testing.T) {
	cfg, err := buildConfig(setupInput{Account: "a", Password: "p", WakeAfterSpeech: true}, nil)
	if err != nil || !cfg.WakeAfterSpeech {
		t.Fatalf("buildConfig lost the flag: %+v %v", cfg, err)
	}
	existing := &xiaobot.Config{Account: "a"}
	out, err := applyRuntime(existing, runtimeInput{ContextMode: "session", WakeAfterSpeech: true})
	if err != nil || !out.WakeAfterSpeech {
		t.Fatalf("applyRuntime lost the flag: %+v %v", out, err)
	}
	if !maskedWake(out) {
		t.Fatal("public config should expose the flag")
	}
}

func maskedWake(cfg xiaobot.Config) bool {
	out := buildPublicConfig(&cfg, deviceMatch{}, "")
	return out.WakeAfterSpeech
}

func TestNormalizeSpeechChars(t *testing.T) {
	if v, err := normalizeSpeechChars(0); err != nil || v != 240 {
		t.Fatalf("default = %d %v", v, err)
	}
	if _, err := normalizeSpeechChars(10); err == nil {
		t.Fatal("too small accepted")
	}
	if _, err := normalizeSpeechChars(2001); err == nil {
		t.Fatal("too large accepted")
	}
	cfg, err := buildConfig(setupInput{Account: "a", Password: "p", SpeechMaxChars: 120}, nil)
	if err != nil || cfg.SpeechMaxChars != 120 {
		t.Fatalf("buildConfig lost limit: %+v %v", cfg, err)
	}
}
