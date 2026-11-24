// Modified or added for XiaoSeek LX04, 2026-10-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package devicevoice

import (
	"strings"
	"testing"
)

func TestSpeechEndEvent(t *testing.T) {
	line := `11-24 13:58:22.914 D/MICO.speech( 1028): [AIVS-GlobalThread-core-81] onPlayFinish`
	if e := ParseEvent(line); e.Kind != "speech_end" {
		t.Fatalf("got %+v", e)
	}
}

func TestAutomaticRouting(t *testing.T) {
	for _, q := range []string{"今天天气怎么样", "请问明天天气怎么样", "明天穿什么衣服", "今天需要带伞吗", "周末适合晒被子吗", "明天可以穿短袖吗", "要带伞吗", "把卧室灯打开", "帮我关闭空调", "空调开着吗", "播放周杰伦的晴天", "设置明天七点的闹钟", "音量小一点", "现在几点", "停止播放"} {
		if !NativeRequest(q) {
			t.Errorf("native command intercepted: %s", q)
		}
	}
	for _, q := range []string{"彩虹是怎么形成的", "唐诗三百首中最好的一首诗是什么", "为什么会下雨", "古代唐朝人穿什么衣服", "解释一下空调的工作原理", "什么是闹钟的机械原理", "帮我写一首关于春天的诗", "翻译你好为英语", "给我推荐几本适合儿童的书", "请问一加一等于几"} {
		if NativeRequest(q) {
			t.Errorf("question routed to native: %s", q)
		}
	}
}
func TestLocalSpeechEvents(t *testing.T) {
	line := `instruction={"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"is_final":true,"results":[{"text":"彩虹怎么形成"}]}}`
	if e := ParseEvent(line); e.Kind != "query" || e.Text != "彩虹怎么形成" {
		t.Fatal(e)
	}
	if e := ParseEvent(`[SpeechManager]:MSG_ASR_FINAL_RESULT:打开卧室灯`); e.Kind != "query" || e.Text != "打开卧室灯" {
		t.Fatal(e)
	}
	if e := ParseEvent(`instruction={"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"is_final":false,"results":[{"text":"彩虹"}]}}`); e.Kind != "" {
		t.Fatal("partial ASR triggered a request")
	}
	if e := ParseEvent(`instruction={"header":{"namespace":"SpeechSynthesizer","name":"Speak"},"payload":{"text":"回答内容"}}`); e.Kind != "speak" || e.Text != "回答内容" {
		t.Fatal(e)
	}
	// Firmware 2.37.64 posts the recognised query as Nlp.Request via eventStr=.
	nlp := `[Binder:10146_6] [MiAivsWrapper]: postEvent=true,eventStr={"header":{"name":"Request","namespace":"Nlp","id":"9b8941ef"},"payload":{"query":"彩虹是怎么形成"},"context":[]}`
	if e := ParseEvent(nlp); e.Kind != "query" || e.Text != "彩虹是怎么形成" {
		t.Fatal(e)
	}
}

func TestRoutingModeOverride(t *testing.T) {
	if (Routing{Mode: "agent"}).Native("现在几点") {
		t.Fatal("agent mode should not route native")
	}
	if !(Routing{Mode: "native"}).Native("彩虹是怎么形成的") {
		t.Fatal("native mode should route everything native")
	}
}

func TestRoutingExtraKeywords(t *testing.T) {
	r := Routing{ExtraAgent: []string{"打开"}}
	if r.Native("打开客厅灯") {
		t.Fatal("extra agent keyword must win")
	}
	r = Routing{ExtraNative: []string{"随机数"}}
	if !r.Native("给我一个随机数") {
		t.Fatal("extra native keyword ignored")
	}
}

func TestRoutingDisableNativeKeyword(t *testing.T) {
	if !(Routing{}).Native("打开客厅灯") {
		t.Fatal("default should be native")
	}
	if (Routing{DisableNative: []string{"打开"}}).Native("打开客厅灯") {
		t.Fatal("disabled keyword still routes native")
	}
}

func TestSpeechTextKeepsShortAnswers(t *testing.T) {
	in := "短回答。"
	if got := SpeechText(in); got != in {
		t.Fatalf("got %q", got)
	}
}

func TestSpeechTextCutsAtSentenceBoundary(t *testing.T) {
	long := strings.Repeat("这是一句测试。", 200) // 1400 runes
	got := SpeechText(long)
	if n := len([]rune(got)); n > 1000 || n < 900 {
		t.Fatalf("length %d out of range", n)
	}
	if !strings.HasSuffix(got, "。") {
		t.Fatalf("not cut at a sentence: %q", got[len(got)-6:])
	}
}

func TestSpeechTextCapsUnpunctuatedText(t *testing.T) {
	got := SpeechText(strings.Repeat("字", 1500))
	if n := len([]rune(got)); n != 1000 {
		t.Fatalf("length = %d", n)
	}
}
