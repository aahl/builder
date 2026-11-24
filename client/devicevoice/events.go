// Modified or added for XiaoSeek LX04, 2026-10-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// Package devicevoice handles the LX04's local speech events without cloud polling.
package devicevoice

import (
	"encoding/json"
	"strings"
)

type Event struct{ Kind, Text string }

func ParseEvent(line string) Event {
	// MICO.speech logs this when the audio it started has actually finished
	// playing, which is later than the last Speak instruction.
	if strings.Contains(line, "onPlayFinish") || strings.Contains(line, "onTtsPlayEnd") {
		return Event{"speech_end", ""}
	}
	if i := strings.Index(line, "MSG_ASR_FINAL_RESULT:"); i >= 0 {
		return Event{"query", strings.TrimSpace(line[i+len("MSG_ASR_FINAL_RESULT:"):])}
	}
	// Firmware 2.37.64 posts the recognised text as Nlp.Request before the
	// native answer starts; 2.42.x also emits RecognizeResult. Accept both the
	// instruction= and eventStr= JSON envelopes so either path is routed.
	for _, marker := range []string{"instruction=", "eventStr="} {
		i := strings.Index(line, marker)
		if i < 0 {
			continue
		}
		var item struct {
			Header struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"header"`
			Payload struct {
				Text    string `json:"text"`
				Query   string `json:"query"`
				Final   bool   `json:"is_final"`
				Results []struct {
					Text string `json:"text"`
				} `json:"results"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(line[i+len(marker):]), &item) != nil {
			continue
		}
		if item.Header.Namespace == "SpeechSynthesizer" && item.Header.Name == "Speak" {
			return Event{"speak", item.Payload.Text}
		}
		if item.Header.Namespace == "Nlp" && item.Header.Name == "Request" && strings.TrimSpace(item.Payload.Query) != "" {
			return Event{"query", strings.TrimSpace(item.Payload.Query)}
		}
		if item.Header.Namespace == "SpeechRecognizer" && item.Header.Name == "RecognizeResult" && item.Payload.Final && len(item.Payload.Results) > 0 {
			return Event{"query", item.Payload.Results[0].Text}
		}
	}
	return Event{}
}

func hasAny(s string, values ...string) bool {
	for _, v := range values {
		if strings.Contains(s, v) {
			return true
		}
	}
	return false
}

// Routing tables for the native/DeepSeek split. The defaults preserve the
// speaker's original behaviour; config can extend them or lift keywords out.
var (
	routeComboTriggers = []string{"今天", "明天", "后天", "现在", "今晚", "今早", "明早", "周末", "这周", "下周", "出门", "外面"}
	routeComboSubjects = []string{"穿什么", "怎么穿", "穿多少", "穿几件", "穿多厚", "穿衣", "短袖", "长袖", "外套", "羽绒服", "凉鞋", "带伞", "雨伞", "晒衣", "晒被", "洗车", "跑步"}
	routeComboPrefixes = []string{"穿什么衣服", "要带伞", "需要带伞", "外面冷吗"}
	routeDeepSeekHints = []string{"为什么", "原理", "解释", "什么是", "介绍一下", "帮我写", "写一首", "写一篇", "翻译", "总结一下", "讲讲", "讲一个", "编一个", "设计一个"}
	routeWeatherWords  = []string{"天气", "空气质量", "紫外线", "日出时间", "日落时间"}
	routeWeatherTerms  = []string{"下雨", "下雪", "气温", "温度", "几度", "带伞", "晒被子"}
	routeWeatherTimes  = []string{"今天", "明天", "后天", "现在", "周末", "这周", "下周"}
	routeDeviceWords   = []string{"今天几号", "现在几点", "几点了", "星期几", "礼拜几", "农历", "音量", "声音大", "声音小", "大声点", "小声点", "静音", "停止播放", "暂停", "继续播放", "换一首", "上一首", "下一首"}
	routeAlarmWords    = []string{"闹钟", "倒计时", "计时器", "提醒我", "叫我起床", "关闭提醒", "取消提醒"}
	routeControlWords  = []string{"打开", "关闭", "开启", "关掉", "关上", "开一下", "关一下", "开大", "关小", "关了", "开灯", "关灯", "调高", "调低", "亮一点", "暗一点", "进入睡眠模式"}
	routeMediaWords    = []string{"放一首", "放首", "听一首", "来一首"}
	routeDeviceNouns   = []string{"空调", "窗帘", "卧室灯", "客厅灯", "风扇", "加湿器", "扫地机", "电视", "插座"}
	routeDeviceVerbs   = []string{"设为", "设置", "调到", "状态", "开了吗", "关了吗", "开着吗", "关着吗"}
	routeGreetings     = []string{"你好", "谢谢", "再见", "小爱同学", "停止", "停下", "不用了"}
)

// Routing decides whether a query stays with the native assistant. The zero
// value keeps the built-in rules; config can force a direction, add keywords,
// or remove built-in native keywords.
type Routing struct {
	Mode          string   // "" / "auto", "agent", "native"
	ExtraNative   []string // always native
	ExtraAgent    []string // always the agent, checked before every native rule
	DisableNative []string // built-in keywords to ignore
}

// Native reports whether the query should be handled by the native assistant.
// Open-ended questions default to DeepSeek, with no required opening phrase.
func (r Routing) Native(query string) bool {
	q := normalizeQuery(query)
	if len(r.ExtraAgent) > 0 && hasAny(q, r.ExtraAgent...) {
		return false
	}
	switch r.Mode {
	case "agent":
		return false
	case "native":
		return true
	}
	if len(r.ExtraNative) > 0 && hasAny(q, r.ExtraNative...) {
		return true
	}
	keep := r.filter()
	if hasAny(q, keep(routeComboTriggers)...) && hasAny(q, keep(routeComboSubjects)...) {
		return true
	}
	for _, prefix := range keep(routeComboPrefixes) {
		if strings.HasPrefix(q, prefix) {
			return true
		}
	}
	if hasAny(q, routeDeepSeekHints...) {
		return false
	}
	if hasAny(q, keep(routeWeatherWords)...) {
		return true
	}
	if hasAny(q, keep(routeWeatherTerms)...) && hasAny(q, keep(routeWeatherTimes)...) {
		return true
	}
	if hasAny(q, keep(routeDeviceWords)...) {
		return true
	}
	if hasAny(q, keep(routeAlarmWords)...) {
		return true
	}
	if hasAny(q, keep(routeControlWords)...) {
		return true
	}
	if strings.HasPrefix(q, "播放") || hasAny(q, keep(routeMediaWords)...) {
		return true
	}
	if hasAny(q, keep(routeDeviceNouns)...) && hasAny(q, keep(routeDeviceVerbs)...) {
		return true
	}
	for _, greeting := range keep(routeGreetings) {
		if strings.TrimRight(q, "，。？！!?") == greeting {
			return true
		}
	}
	return false
}

// filter returns a helper that drops disabled keywords from a built-in table.
func (r Routing) filter() func([]string) []string {
	if len(r.DisableNative) == 0 {
		return func(list []string) []string { return list }
	}
	disabled := make(map[string]bool, len(r.DisableNative))
	for _, word := range r.DisableNative {
		disabled[strings.TrimSpace(word)] = true
	}
	return func(list []string) []string {
		kept := make([]string, 0, len(list))
		for _, word := range list {
			if !disabled[word] {
				kept = append(kept, word)
			}
		}
		return kept
	}
}

func normalizeQuery(query string) string {
	q := strings.TrimSpace(query)
	return strings.TrimLeft(strings.TrimPrefix(q, "请问"), " ，,。？！?!")
}

// NativeRequest keeps the historical behaviour for callers without config.
func NativeRequest(query string) bool {
	return Routing{}.Native(query)
}

// DefaultMaxSpeechRunes is used when config does not override the limit.
const DefaultMaxSpeechRunes = 1000

// SpeechText applies the default limit; see SpeechTextLimit.
func SpeechText(s string) string { return SpeechTextLimit(s, DefaultMaxSpeechRunes) }

// SpeechTextLimit flattens Markdown and caps the spoken length. Anything longer
// is cut at the last sentence end inside the limit, so playback never stops in
// the middle of a word.
func SpeechTextLimit(s string, limit int) string {
	s = strings.NewReplacer("**", "", "#", "", "`", "", "\n", " ").Replace(strings.TrimSpace(s))
	if limit <= 0 {
		limit = DefaultMaxSpeechRunes
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	window := r[:limit]
	for i := len(window) - 1; i > 0; i-- {
		switch window[i] {
		case '。', '！', '？', '!', '?', '；', ';':
			return string(window[:i+1])
		}
	}
	return string(window)
}
