// Modified or added for XiaoSeek LX04 Web Setup. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// speak.go speaks the setup PIN through the Android audio framework. Direct
// ALSA playback (tinyplay) fights the vendor HAL over the PCM device and can
// wedge it in XRUN, so the audio is handed to MediaPlayer through a tiny
// app_process dex instead. Files must live on /sdcard: app_process runs in the
// mediaserver SELinux domain and cannot read the private app directory.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ttsEndpoint   = "https://fanyi.baidu.com/gettts"
	ttsTextPrefix = "配置码 "
	ttsAudioPath  = "/sdcard/.lx04-pin.mp3"
	playerDexName = "pinsay.dex"
	playerClass   = "com.lx04.Say"
	playerTimeout = 25 * time.Second
)

var (
	speakMu       sync.Mutex
	speakLastTime time.Time
	speakMinGap   = 3 * time.Second
)

// Android has no usable /etc/resolv.conf, so Go's default resolver falls back
// to [::1]:53 and fails. Resolve through the DNS the device actually uses.
func dnsServer() string {
	if v := strings.TrimSpace(os.Getenv("XIAOBOT_DNS_SERVER")); v != "" {
		return v
	}
	if data, err := os.ReadFile(filepath.Join(appDir, "dns-server.txt")); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	for _, prop := range []string{"net.dns1", "net.dns2"} {
		out, err := exec.Command("/system/bin/getprop", prop).Output()
		if err != nil {
			continue
		}
		addr := strings.TrimSpace(string(out))
		if addr == "" {
			continue
		}
		if strings.Contains(addr, ":") && !strings.HasPrefix(addr, "[") {
			return "[" + addr + "]:53"
		}
		return addr + ":53"
	}
	return ""
}

func ttsHTTPClient() *http.Client {
	server := dnsServer()
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	if server != "" {
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "udp", server)
			},
		}
		dialer.Resolver = resolver
	}
	return &http.Client{
		Timeout:   12 * time.Second,
		Transport: &http.Transport{DialContext: dialer.DialContext},
	}
}

var chineseDigits = [...]string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

// pinSpeechText turns "314159" into "配置码 三 一 四 一 五 九" so the TTS voice
// reads each digit separately instead of as one large number.
func pinSpeechText(pin string) string {
	parts := make([]string, 0, len(pin))
	for _, r := range pin {
		if r >= '0' && r <= '9' {
			parts = append(parts, chineseDigits[r-'0'])
		}
	}
	if len(parts) == 0 {
		return ttsTextPrefix
	}
	return ttsTextPrefix + strings.Join(parts, " ")
}

func ttsURL(text string) string {
	q := url.Values{}
	q.Set("lan", "zh")
	q.Set("text", text)
	q.Set("spd", "3")
	q.Set("source", "web")
	return ttsEndpoint + "?" + q.Encode()
}

func fetchTTS(text string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, ttsURL(text), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 8.1.0)")
	req.Header.Set("Referer", "https://fanyi.baidu.com/")
	resp, err := ttsHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tts status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "audio/") {
		return nil, fmt.Errorf("tts returned %q", ct)
	}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(audio) < 512 {
		return nil, errors.New("tts audio too short")
	}
	return audio, nil
}

// speakPIN synthesises the PIN and plays it once. The caller is expected to
// rate-limit repeated calls.
func speakPIN(pin string) error {
	speakMu.Lock()
	if wait := speakMinGap - time.Since(speakLastTime); wait > 0 {
		speakMu.Unlock()
		return fmt.Errorf("请稍后再试")
	}
	speakLastTime = time.Now()
	speakMu.Unlock()

	audio, err := fetchTTS(pinSpeechText(pin))
	if err != nil {
		return err
	}
	if err := os.WriteFile(ttsAudioPath, audio, 0600); err != nil {
		return err
	}
	defer os.Remove(ttsAudioPath)
	return playAudio(ttsAudioPath)
}

func playAudio(path string) error {
	dex := filepath.Join(appDir, playerDexName)
	if _, err := os.Stat(dex); err != nil {
		return errors.New("pinsay.dex 缺失")
	}
	cmd := exec.Command("/system/bin/app_process", "/system/bin", playerClass, path)
	cmd.Env = append(os.Environ(), "CLASSPATH="+dex)
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(playerTimeout):
		_ = cmd.Process.Kill()
		return errors.New("播放超时")
	}
}
