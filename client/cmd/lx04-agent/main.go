// Modified or added for XiaoSeek LX04, 2026-10-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// Standalone LX04 agent: native ASR, automatic routing, DeepSeek, native TTS.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"xiaobot"
	"xiaobot/deepseekweb"
	"xiaobot/devicevoice"
	"xiaobot/jarvis/openai"
	"xiaobot/runtimeenv"
	"xiaobot/voiceanswer"
)

type agent struct {
	mu          sync.Mutex
	gate        *devicevoice.AudioGate
	box         *xiaobot.XiaoMi
	client      *openai.Client
	answerer    *voiceanswer.Engine
	config      *xiaobot.Config
	conv        *convStore
	routing     devicevoice.Routing
	generation  int
	cancel      context.CancelFunc
	pending     string
	speakUntil  time.Time
	spokenAt    time.Time
	spokenChars int
	// ownedMedia marks that the current query made the device start playing
	// something (news, music): the agent pauses it and keeps it paused, while
	// playback that was already running keeps running.
	ownedMedia bool
	lastQuery  string
	lastAt     time.Time
}

// Network errors can include signed login URLs. Keep those URLs out of logs.
func safeError(err error) string {
	var request *url.Error
	if errors.As(err, &request) {
		return fmt.Sprintf("%s: %v", request.Op, request.Err)
	}
	return err.Error()
}

func (a *agent) restore() {
	if err := a.gate.Restore(); err != nil {
		log.Print("audio recovery failed; recovery file retained")
	}
}
func (a *agent) onSpeak(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Match by time window instead of exact text: MICO may normalise or shorten
	// what it echoes back, and a mismatch used to leave the output muted.
	if a.speakUntil.IsZero() || time.Now().After(a.speakUntil) {
		return
	}
	a.speakUntil = time.Time{}
	a.pending = ""
	received := len([]rune(strings.TrimSpace(text)))
	a.restore()
	log.Printf("agent speech received locally chars=%d; audio restored", received)
}
func (a *agent) onQuery(query string) {
	q := strings.TrimSpace(query)
	if q == "" {
		return
	}
	// Sample before the native pipeline gets a chance to start playback, so
	// "was this query playing something already" stays answerable.
	mediaBefore := a.box.MediaPlaying()
	a.mu.Lock()
	defer a.mu.Unlock()
	if q == a.lastQuery && time.Since(a.lastAt) < 2*time.Second {
		return
	}
	a.lastQuery = q
	a.lastAt = time.Now()
	a.generation++
	generation := a.generation
	if a.cancel != nil {
		a.cancel()
	}
	a.pending = ""
	a.ownedMedia = false
	if a.routing.Native(q) {
		a.restore()
		log.Printf("route=native mode=%s", a.routing.Mode)
		return
	}
	if err := a.gate.Mute(); err != nil {
		a.restore()
		log.Print("audio gate unavailable; native answer retained")
		return
	}
	key := a.conv.key("")
	history := a.conv.history(key, time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(a.config.AnswerTimeoutSec)*time.Second)
	a.cancel = cancel
	log.Printf("route=agent query=%s", q)
	go a.answer(ctx, generation, q, key, history, mediaBefore)
	// Bounded watchdog restores audio even if the network or native TTS stalls.
	go func() {
		<-ctx.Done()
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.generation != generation {
			return
		}
		a.pending = ""
		a.restore()
	}()
}
func (a *agent) answer(ctx context.Context, generation int, query, key string, history []voiceanswer.Turn, mediaBefore bool) {
	started := time.Now()
	response, err := a.answerer.Answer(ctx, query, history)
	text := devicevoice.SpeechTextLimit(response.Text, a.config.SpeechMaxChars)
	if len(response.Searches) > 0 {
		data, _ := json.MarshalIndent(struct {
			Question string                     `json:"question"`
			At       time.Time                  `json:"at"`
			Searches []voiceanswer.SearchRecord `json:"searches"`
		}{query, time.Now(), response.Searches}, "", "  ")
		os.WriteFile(filepath.Join(filepath.Dir(a.gate.Path), "last-search.json"), data, 0600)
		log.Printf("web search completed: %d search calls", len(response.Searches))
	}
	if err != nil {
		text = "网络请求暂时没有成功，请稍后再试。"
		if errors.Is(err, deepseekweb.ErrSearch) {
			text = "这次联网搜索没有成功，暂时无法核实最新信息，请稍后再试。"
		}
		log.Print("answer request failed; preparing bounded spoken feedback")
	}
	if text == "" {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.generation == generation {
			a.restore()
		}
		return
	}
	a.mu.Lock()
	if a.generation != generation || ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	a.pending = text
	a.spokenAt = time.Now()
	a.spokenChars = len([]rune(text))
	// Playback this query started is paused while the output is still muted,
	// so restoring the audio cannot revive a native news broadcast mid-stream.
	// Playback that was already running keeps running.
	a.ownedMedia = !mediaBefore
	waitUntilFinish := a.config.WakeAfterSpeech
	spokenAt := a.spokenAt
	a.speakUntil = time.Now().Add(20 * time.Second)
	a.mu.Unlock()
	if !mediaBefore && a.box.PauseMedia() {
		log.Print("paused playback started by this query")
	}
	if waitUntilFinish {
		a.armSpeechFallback(spokenAt, len([]rune(text)))
	}
	log.Printf("agent answer ready in %s: %s", time.Since(started).Round(time.Millisecond), text)
	err = a.box.MiTTS(text)
	a.armSpeakFallback()
	a.mu.Lock()
	if a.generation != generation {
		a.mu.Unlock()
		return
	}
	if err != nil {
		a.pending = ""
		a.restore()
		log.Printf("native TTS request failed; audio restored: %s", safeError(err))
		a.mu.Unlock()
		return
	}
	historyText := strings.TrimSpace(response.Text)
	if historyText == "" {
		historyText = text
	}
	a.conv.append(key, query, historyText, time.Now())
	a.mu.Unlock()
	// Fallback for a native build that does not log its Speak instruction.
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.generation == generation && a.pending != "" {
		a.pending = ""
		a.restore()
		log.Print("TTS accepted; audio restored by fallback")
	}
}

func main() {
	configPath := flag.String("config", "/data/adb/lx04-deepseek/config.json", "private config")
	restoreOnly := flag.Bool("restore-audio", false, "restore saved playback state and exit")
	flag.Parse()
	xiaobot.FixedZone()
	gate := &devicevoice.AudioGate{Path: filepath.Join(filepath.Dir(*configPath), ".audio-restore.json")}
	if err := gate.Restore(); err != nil {
		log.Fatal("could not restore saved audio state")
	}
	if *restoreOnly {
		return
	}
	if !devicevoice.SupportedAudioService() {
		log.Fatal("unsupported audio service; no audio changes made")
	}
	if runtimeenv.ConfigureDNSFromEnv() != nil {
		log.Fatal("invalid DNS configuration")
	}
	cfg, err := xiaobot.NewConfigFromFile(*configPath)
	if err != nil || cfg == nil || cfg.NeedSetup() || cfg.Hardware != "LX04" {
		log.Fatal("speaker configuration incomplete")
	}
	box := xiaobot.NewXiaoMi(cfg)
	if err := box.InitMiBox(); err != nil {
		log.Fatalf("Xiaomi session initialization failed: %s", safeError(err))
	}
	client := openai.NewClient(cfg.OpenAIKey, cfg.OpenAIBackend, "")
	client.GPTOptions = cfg.RequestOptions()
	maxTokens := 512
	switch cfg.ThinkingMode {
	case "low", "high":
		maxTokens = 4096
	case "max":
		maxTokens = 8192
	}
	answerer := &voiceanswer.Engine{Chat: client, Search: deepseekweb.NewClient(cfg.OpenAIKey), Model: cfg.Bot, Prompt: cfg.Prompt, MaxTokens: maxTokens}
	answerer.Tools = append(loadMCPTools(cfg), shellExecTool())
	conv := newConvStore(cfg.ContextMode, cfg.ContextTurns, time.Duration(cfg.ContextTTLSec)*time.Second)
	routing := devicevoice.Routing{
		Mode:          cfg.Routing.Mode,
		ExtraNative:   cfg.Routing.ExtraNative,
		ExtraAgent:    cfg.Routing.ExtraAgent,
		DisableNative: cfg.Routing.DisableNative,
	}
	a := &agent{gate: gate, box: box, client: client, config: cfg, answerer: answerer, conv: conv, routing: routing}
	log.Printf("context=%s turns=%d ttl=%ds thinking=%s timeout=%ds tools=%d routing=%s", cfg.ContextMode, cfg.ContextTurns, cfg.ContextTTLSec, cfg.ThinkingMode, cfg.AnswerTimeoutSec, len(answerer.Tools), routingMode(routing))
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	go func() {
		<-ctx.Done()
		a.mu.Lock()
		if a.cancel != nil {
			a.cancel()
		}
		a.restore()
		a.mu.Unlock()
	}()
	defer a.restore()
	cmd := exec.CommandContext(ctx, "/system/bin/logcat", "-v", "raw", "-T", time.Now().Format("01-02 15:04:05.000"), "MICO.cap:I", "MICO.speech:I", "MICO.ope:I", "*:S")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		log.Fatal("local speech pipe failed")
	}
	cmd.Stderr = os.Stderr
	if cmd.Start() != nil {
		log.Fatal("could not start local speech listener")
	}
	log.Print("ready: native ASR, automatic routing, on-device DeepSeek client")
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		e := devicevoice.ParseEvent(scanner.Text())
		switch e.Kind {
		case "query":
			a.onQuery(e.Text)
		case "speak":
			a.onSpeak(e.Text)
		case "speech_end":
			a.onSpeechEnd()
		}
	}
	if scanner.Err() != nil {
		fmt.Fprintln(os.Stderr, "local speech listener read failed")
	}
	if ctx.Err() == nil {
		log.Print("local speech listener stopped; agent exiting for supervised restart")
	}
	cancel()
	cmd.Wait()
}

func routingMode(r devicevoice.Routing) string {
	if r.Mode != "" {
		return r.Mode
	}
	return "auto"
}

// onSpeechEnd records when the device actually finished playing the answer, so
// a truncated announcement can be told apart from a slow one.
func (a *agent) onSpeechEnd() {
	a.mu.Lock()
	chars, started := a.spokenChars, a.spokenAt
	a.mu.Unlock()
	if chars == 0 || started.IsZero() || time.Since(started) > 3*time.Minute {
		return
	}
	a.mu.Lock()
	a.spokenAt = time.Time{}
	a.spokenChars = 0
	a.mu.Unlock()
	log.Printf("tts finished chars=%d elapsed=%.1fs", chars, time.Since(started).Seconds())
	if a.config.WakeAfterSpeech {
		a.wakeForNextTurn("speech finished")
	}
}

// wakeForNextTurn asks the device to enter its listening state right after the
// answer, so the user can continue without saying the wake word again. Only
// playback started by this query is paused again (in case MICO resumed it for
// the wake); the user's own music keeps playing.
func (a *agent) wakeForNextTurn(reason string) {
	a.mu.Lock()
	generation := a.generation
	owned := a.ownedMedia
	a.mu.Unlock()
	go func() {
		if owned {
			a.box.PauseMedia()
		}
		a.mu.Lock()
		stale := a.generation != generation
		if !stale {
			a.restore()
		}
		a.mu.Unlock()
		if stale {
			// A new question arrived while the pause ran; the device is already
			// engaged and must not be woken again mid-sentence.
			return
		}
		a.box.WakeUp()
		log.Printf("wake triggered after %s", reason)
	}()
}

// armSpeechFallback restores the microphone if MICO never reports playback end,
// so a missed log line cannot leave the speaker deaf.
func (a *agent) armSpeechFallback(started time.Time, chars int) {
	after := time.Duration(chars) * 250 * time.Millisecond
	if after < 20*time.Second {
		after = 20 * time.Second
	}
	if after > 6*time.Minute {
		after = 6 * time.Minute
	}
	time.AfterFunc(after, func() {
		a.mu.Lock()
		if a.spokenAt.IsZero() || !a.spokenAt.Equal(started) {
			a.mu.Unlock()
			return
		}
		a.spokenAt = time.Time{}
		a.spokenChars = 0
		a.restore()
		wake := a.config.WakeAfterSpeech
		a.mu.Unlock()
		log.Print("speech end not observed; audio restored by fallback")
		if wake {
			a.wakeForNextTurn("speech timeout")
		}
	})
}

// armSpeakFallback restores the output if the device never echoes a Speak
// instruction for our TTS, so a dropped request cannot leave it muted.
func (a *agent) armSpeakFallback() {
	time.AfterFunc(15*time.Second, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.speakUntil.IsZero() {
			return
		}
		a.speakUntil = time.Time{}
		a.restore()
		log.Print("speech not observed; audio restored by fallback")
	})
}
