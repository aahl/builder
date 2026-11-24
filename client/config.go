package xiaobot

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// 配置文件
var ConfigFile string

type Config struct {
	Hardware string `json:"hardware" toml:"hardware"` //硬件类型
	Account  string `json:"account" toml:"account"`   //小米账号
	Password string `json:"password" toml:"password"` //密码
	MiDID    string `json:"mi_did" toml:"mi_did"`     //设备did

	Bot           string                 `json:"bot" toml:"bot"`                         //使用的 bot 类型，目前支持gpt3,chatgptapi和newbing
	OpenAIKey     string                 `json:"openai_key" toml:"openai_key"`           //openai的apikey
	OpenAIBackend string                 `json:"openai_backend" toml:"openai_backend"`   //请注意，此处你输入的 api 地址应该是'https://xxxx/v1'的字样
	Proxy         string                 `json:"proxy,omitempty" toml:"proxy,omitempty"` //支持 HTTP 代理，传入 http proxy URL
	GPTOptions    map[string]interface{} `json:"gpt_options" toml:"gpt_options"`         //OpenAI API 的参数字典

	ContextMode   string `json:"context_mode" toml:"context_mode"`       // off|session|speaker
	ContextTurns  int    `json:"context_turns" toml:"context_turns"`     // 1..200
	ContextTTLSec int    `json:"context_ttl_sec" toml:"context_ttl_sec"` // >=0, 0=never expire

	ThinkingMode string `json:"thinking_mode" toml:"thinking_mode"` // off|low|high|max

	AnswerTimeoutSec int           `json:"answer_timeout_sec" toml:"answer_timeout_sec"`       // 10..120, default 30
	MCPServers       []MCPServer   `json:"mcp_servers,omitempty" toml:"mcp_servers,omitempty"` // Streamable HTTP MCP endpoints
	Routing          RoutingConfig `json:"routing,omitempty" toml:"routing,omitempty"`         // native vs DeepSeek split

	// WakeAfterSpeech triggers a wake-up as soon as MICO reports that the answer
	// finished playing, so the user can speak the next turn without saying the
	// wake word again.
	WakeAfterSpeech bool `json:"wake_after_speech" toml:"wake_after_speech"`

	// SpeechMaxChars caps what is handed to the device TTS. MICO rejects long
	// utterances outright, so the limit stays conservative and configurable.
	SpeechMaxChars int `json:"speech_max_chars,omitempty" toml:"speech_max_chars,omitempty"`

	Keywords             []string `json:"keyword" toml:"keyword"`                             //自定义请求词列表	["请问"]
	ChangePromptKeywords []string `json:"change_prompt_keyword" toml:"change_prompt_keyword"` //更改提示词触发列表	["更改提示词"]
	Thinkingwords        []string `json:"thinking" toml:"thinking"`                           //小爱思考说词
	Prompt               string   `json:"prompt" toml:"prompt"`                               //自定义prompt	请用100字以内回答
	MuteXiaoAI           bool     `json:"mute_xiaoai" toml:"mute_xiaoai"`                     //快速停掉小爱自己的回答，可以快速停掉小爱的回答
	UseCommand           bool     `json:"use_command" toml:"use_command"`                     //使用 MI command 与小爱交互，目前已知 LX04 和 L05B L05C 可能需要使用 true

	StartConversation []string `json:"start_conversation" toml:"start_conversation"` //开始持续对话关键词	开始持续对话
	EndConversation   []string `json:"end_conversation" toml:"end_conversation"`     //结束持续对话关键词	结束持续对话

	//使用大模型流式响应，获得更快的响应
	Stream bool `json:"stream" toml:"stream"`

	//是否打印详细日志
	Verbose bool `json:"verbose" toml:"verbose"`

	TokenPath string `json:"-" toml:"-"` //`json:"token_path" toml:"token_path"`

	MusicPath string `json:"music_path" toml:"music_path"`

	QueryJS string            `json:"-" toml:"-"`
	TaskJS  map[string]string `json:"-" toml:"-"`
}

func (c *Config) NeedSetup() bool {
	ParseHardwareCommandDict("xiaomi.ini") //初始化硬件信息

	return c.Account == "" || c.Password == "" || c.Hardware == "" || c.MiDID == ""
}

func (c *Config) PostInit() error {

	if v := os.Getenv("MI_USER"); v != "" {
		c.Account = v
	}
	if v := os.Getenv("MI_PASS"); v != "" {
		c.Password = v
	}
	if v := os.Getenv("MI_DID"); v != "" {
		c.MiDID = v
	}
	if v := os.Getenv("OPENAI_API_KEY"); v != "" {
		c.OpenAIKey = v
	}
	if v := os.Getenv("OPENAI_MODEL"); v != "" {
		c.Bot = v
	}
	if v := os.Getenv("OPENAI_BASE_URL"); v != "" {
		c.OpenAIBackend = v
	}
	if v := os.Getenv("MUSIC_PATH"); v != "" {
		c.MusicPath = v
	}
	if c.TokenPath == "" {
		c.TokenPath = filepath.Join(os.Getenv("HOME"), ".mi.token")
	}
	if len(c.Keywords) == 0 {
		c.Keywords = JarvisKeyWords
	}
	if c.Bot == "" {
		c.Bot = "gpt"
	}
	if c.QueryJS == "" {
		if bytes, err := os.ReadFile(GetExecutableDir() + "/query.bot"); err == nil {
			c.QueryJS = strings.TrimSpace(string(bytes))
		}
	}
	if c.TaskJS == nil {
		c.TaskJS = make(map[string]string)
		// 使用Glob函数匹配所有.bot文件，支持通配符
		filePaths, err := filepath.Glob(GetExecutableDir() + "/*.bot")
		if err == nil {
			// 遍历匹配到的文件
			for _, filePath := range filePaths {
				// 读取文件内容
				content, err := os.ReadFile(filePath)
				if err != nil {
					continue
				}
				// 获取文件名（不含路径）
				filename := filepath.Base(filePath)
				// 移除.bot后缀作为key
				key := strings.TrimSuffix(filename, ".bot")
				if key != "query" {
					c.TaskJS[key] = strings.TrimSpace(string(content))
				}
			}
		}
	}
	c.Normalize()
	return nil
}

// Normalize applies bounded defaults for context and thinking options.
// RoutingConfig tweaks the keyword rules that decide whether a query keeps the
// native assistant. Empty fields keep the built-in behaviour.
type RoutingConfig struct {
	Mode          string   `json:"mode,omitempty" toml:"mode,omitempty"` // auto|agent|native
	ExtraNative   []string `json:"extra_native,omitempty" toml:"extra_native,omitempty"`
	ExtraAgent    []string `json:"extra_agent,omitempty" toml:"extra_agent,omitempty"`
	DisableNative []string `json:"disable_native,omitempty" toml:"disable_native,omitempty"`
}

// MCPServer describes one Streamable HTTP MCP endpoint. Disabled servers are
// skipped at startup; headers are sent verbatim on every request.
type MCPServer struct {
	Name       string            `json:"name" toml:"name"`
	URL        string            `json:"url" toml:"url"`
	Headers    map[string]string `json:"headers,omitempty" toml:"headers,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty" toml:"timeout_sec,omitempty"`
	Disabled   bool              `json:"disabled,omitempty" toml:"disabled,omitempty"`
}

func (c *Config) Normalize() {
	switch c.ContextMode {
	case "off", "session", "speaker":
	default:
		c.ContextMode = "session"
	}
	if c.ContextTurns == 0 {
		c.ContextTurns = 20
	}
	if c.ContextTurns < 1 {
		c.ContextTurns = 1
	}
	if c.ContextTurns > 200 {
		c.ContextTurns = 200
	}
	if c.ContextTTLSec < 0 {
		c.ContextTTLSec = 0
	}
	switch c.ThinkingMode {
	case "off", "low", "high", "max":
	default:
		c.ThinkingMode = "off"
	}
	if c.SpeechMaxChars == 0 {
		c.SpeechMaxChars = 240
	}
	if c.SpeechMaxChars < 20 {
		c.SpeechMaxChars = 20
	}
	if c.SpeechMaxChars > 2000 {
		c.SpeechMaxChars = 2000
	}
	if c.AnswerTimeoutSec == 0 {
		c.AnswerTimeoutSec = 30
	}
	if c.AnswerTimeoutSec < 10 {
		c.AnswerTimeoutSec = 10
	}
	if c.AnswerTimeoutSec > 120 {
		c.AnswerTimeoutSec = 120
	}
	c.MCPServers = normalizeMCPServers(c.MCPServers)
	c.Routing = normalizeRouting(c.Routing)
}

func normalizeRouting(in RoutingConfig) RoutingConfig {
	switch strings.ToLower(strings.TrimSpace(in.Mode)) {
	case "auto", "":
		in.Mode = ""
	case "agent":
		in.Mode = "agent"
	case "native":
		in.Mode = "native"
	default:
		in.Mode = ""
	}
	in.ExtraNative = cleanKeywords(in.ExtraNative)
	in.ExtraAgent = cleanKeywords(in.ExtraAgent)
	in.DisableNative = cleanKeywords(in.DisableNative)
	return in
}

func cleanKeywords(in []string) []string {
	var out []string
	for _, word := range in {
		word = strings.TrimSpace(word)
		if word != "" {
			out = append(out, word)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeMCPServers drops unusable endpoints and fills safe defaults so the
// agent never sends a request to an empty URL.
func normalizeMCPServers(in []MCPServer) []MCPServer {
	if len(in) == 0 {
		return nil
	}
	out := make([]MCPServer, 0, len(in))
	seen := map[string]bool{}
	for _, srv := range in {
		srv.Name = strings.TrimSpace(srv.Name)
		srv.URL = strings.TrimSpace(srv.URL)
		if srv.URL == "" {
			continue
		}
		if srv.Name == "" {
			srv.Name = hostOf(srv.URL)
		}
		if srv.Name == "" {
			continue
		}
		if seen[srv.Name] {
			continue
		}
		seen[srv.Name] = true
		if srv.TimeoutSec == 0 {
			srv.TimeoutSec = 8
		}
		if srv.TimeoutSec < 1 {
			srv.TimeoutSec = 1
		}
		if srv.TimeoutSec > 60 {
			srv.TimeoutSec = 60
		}
		if len(srv.Headers) == 0 {
			srv.Headers = nil
		}
		out = append(out, srv)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// RequestOptions merges the configured thinking mode into the advanced
// gpt_options map without exposing a second source of truth.
func (c *Config) RequestOptions() map[string]interface{} {
	opts := make(map[string]interface{}, len(c.GPTOptions)+2)
	for k, v := range c.GPTOptions {
		opts[k] = v
	}
	if c.ThinkingMode == "off" || c.ThinkingMode == "" {
		opts["thinking"] = map[string]string{"type": "disabled"}
		delete(opts, "reasoning_effort")
	} else {
		opts["thinking"] = map[string]string{"type": "enabled"}
		opts["reasoning_effort"] = c.ThinkingMode
	}
	return opts
}

func NewConfigFromFile(path string) (*Config, error) {
	config := &Config{}
	if err := config.ReadFromFile(path); err != nil {
		return nil, err
	}
	return config, nil
}

func NewConfigFromOptions(options map[string]interface{}) (*Config, error) {
	config := &Config{}

	if options["config"] != nil {
		err := config.ReadFromFile(options["config"].(string))
		if err != nil {
			return nil, err
		}
	}

	for key, value := range options {
		switch key {
		case "hardware":
			config.Hardware = value.(string)
		case "account":
			config.Account = value.(string)
		case "password":
			config.Password = value.(string)
		case "openai_key":
			config.OpenAIKey = value.(string)
		case "proxy":
			config.Proxy = value.(string)
		case "mi_did":
			config.MiDID = value.(string)
		case "keyword":
			config.Keywords = strings.Split(value.(string), ",")
		case "thinking":
			config.Thinkingwords = strings.Split(value.(string), ",")
		case "change_prompt_keyword":
			config.ChangePromptKeywords = strings.Split(value.(string), ",")
		case "prompt":
			config.Prompt = value.(string)
		case "mute_xiaoai":
			config.MuteXiaoAI = value.(bool)
		case "bot":
			config.Bot = value.(string)
		case "use_command":
			config.UseCommand = value.(bool)
		case "verbose":
			config.Verbose = value.(bool)
		case "start_conversation":
			config.StartConversation = strings.Split(value.(string), ",")
		case "end_conversation":
			config.EndConversation = strings.Split(value.(string), ",")
		case "stream":
			config.Stream = value.(bool)
		case "gpt_options":
			config.GPTOptions = value.(map[string]interface{})
		case "token_path":
			//config.TokenPath = value.(string)
		case "music_path":
			config.MusicPath = value.(string)
		}
	}

	err := config.PostInit()
	if err != nil {
		return nil, err
	}
	return config, nil
}

func (c *Config) readFromJson(configPath string) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, c)
}

func (c *Config) readFromTOML(configPath string) error {
	_, err := toml.DecodeFile(configPath, c)
	return err
}

func (c *Config) ReadFromFile(configPath string) (err error) {
	ConfigFile = configPath

	if strings.HasSuffix(configPath, ".toml") {
		err = c.readFromTOML(configPath)
	} else if strings.HasSuffix(configPath, ".json") {
		err = c.readFromJson(configPath)
	} else {
		return errors.New("invalid config file type")
	}
	if err != nil {
		return err
	}
	return c.PostInit()
}

const LatestAskApi = "https://userprofile.mina.mi.com/device_profile/v2/conversation?source=dialogu&hardware={hardware}&timestamp={timestamp}&limit=2"
const WakeupKeyword = "小爱同学"
const MicoApi = "micoapi"

// 不同型号使用不同的siid/piid组合控制语音功能
var HardwareCommandDict = map[string][5]string{
	//hardware: (tts_command, action_command, wakeup_command, playing_state[siid,piid,value], 使用play_musci接口的设备)
	"OH2":   {"5-3", "5-4", "5-1", "3,1,1", "1"}, // Xiaomi 智能音箱 Pro
	"OH2P":  {"7-3", "7-4", "7-1", "", "1"},      // Xiaomi 智能音箱 Pro
	"LX06":  {"5-1", "5-5", "5-3", "", ""},       // 小爱音箱 Pro
	"S12":   {"5-1", "5-5", "5-3", "", ""},       // 小米 AI 音箱
	"S12A":  {"5-1", "5-5", "5-3", "", ""},       // 小米 AI 音箱
	"L15A":  {"7-3", "7-4", "7-1", "", ""},       // 小米 AI 音箱（第二代）
	"LX5A":  {"5-1", "5-5", "5-3", "", ""},       // 小爱红外版
	"LX05A": {"5-1", "5-5", "5-3", "", ""},       // 小爱红外版
	"LX05":  {"5-1", "5-4", "5-3", "", "1"},      // 小米小爱音箱Play（2019 款）
	"X10A":  {"7-3", "7-4", "7-1", "", "1"},      // 小米智能家庭屏10
	"L17A":  {"7-3", "7-4", "7-1", "", ""},       // Xiaomi Sound Pro

	"L06A":  {"5-1", "5-5", "5-2", "", "1"},      // 小爱音箱
	"LX01":  {"5-1", "5-5", "5-2", "", ""},       // 小爱音箱 mini
	"L05B":  {"5-3", "5-4", "5-1", "", "1"},      // 小爱音箱 Play
	"L05C":  {"5-3", "5-4", "5-1", "3,1,1", "1"}, // 小米小爱音箱Play增强版
	"L09A":  {"3-1", "3-5", "3-2", "2,1,1", ""},  // 小爱音箱 Art
	"LX04":  {"5-1", "5-4", "5-2", "", "1"},      // 小爱触屏音箱
	"ASX4B": {"5-3", "5-4", "5-1", "", "1"},      // Xiaomi 智能家庭屏 Mini
	"X6A":   {"7-3", "7-4", "7-1", "", "1"},      // 小米智能家庭屏6
	"X08E":  {"7-3", "7-4", "7-1", "", "1"},      // Redmi 小爱触屏音箱 Pro 8 英寸
	"L07A":  {"5-1", "5-5", "5-3", "", ""},       // Redmi小爱音箱Play(l7a)
	// add more here https://home.miot-spec.com/
}

/*
# 需要使用 play_musci 接口的设备型号
/*_USE_PLAY_MUSIC_API = [

	"LX04",
	"LX05",
	"L05B",
	"L05C",
	"L06",
	"L06A",
	"X08A",
	"X10A",
	"X08C",
	"X08E",
	"X8F",
	"X4B",
	"OH2",
	"OH2P",
	"X6A",

]
*/
func ParseHardwareCommandDict(filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// 跳过空行和注释行
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}

		// 移除行尾注释
		if idx := strings.Index(line, "//"); idx != -1 {
			line = strings.TrimSpace(line[:idx])
		}
		if idx := strings.Index(line, "#"); idx != -1 {
			line = strings.TrimSpace(line[:idx])
		}

		// 解析键值对
		l := strings.Split(line, ":")
		if len(l) != 2 {
			continue // 跳过解析失败的行
		}
		key := l[0]
		values := strings.Split(l[1], ",")
		// 转换为固定长度数组
		var attr [5]string
		for i, v := range values {
			if i >= 5 {
				break
			}
			attr[i] = v
		}
		HardwareCommandDict[key] = attr
	}

	return nil
}

var DefaultCommand = [5]string{"5-3", "5-4", "5-1", "3,1", "1"}

var JarvisKeyWords = []string{"请", "你", "帮我"}
var ChangePromptKeyWord = []string{"你是", "我是"}
var Prompt = "以下请用100字以内回答，请只回答文字不要带链接"
