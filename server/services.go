package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// 每次访谈、整理或通话取一份完整设置。已经接通的电话始终使用同一组服务。
type services struct {
	model  textModel
	voice  speech
	notice string
}

func (s *server) currentServices() services {
	s.serviceMu.Lock()
	defer s.serviceMu.Unlock()
	return s.services
}

func readServices(get func(string) string) services {
	value := func(name string) string { return strings.TrimSpace(get(name)) }
	silence, _ := strconv.Atoi(cmp.Or(value("asr_silence_ms"), "1200"))
	return services{
		model: textModel{
			protocol: cmp.Or(value("llm_protocol"), "openai_chat"),
			baseURL:  strings.TrimRight(value("llm_base_url"), "/"),
			name:     value("llm_model"),
			key:      value("llm_api_key"),
		},
		voice: speech{
			key:      value("dashscope_api_key"),
			endpoint: cmp.Or(value("speech_ws_url"), "wss://dashscope.aliyuncs.com/api-ws/v1/realtime"),
			asr:      cmp.Or(value("asr_model"), "qwen3-asr-flash-realtime"),
			silence:  silence,
			tts:      cmp.Or(value("tts_model"), "qwen3-tts-flash-realtime"),
			voice:    cmp.Or(value("tts_voice"), "Cherry"),
		},
	}
}

func (m textModel) rootURL() string {
	if m.protocol == "anthropic_messages" {
		return cmp.Or(m.baseURL, "https://api.anthropic.com/v1")
	}
	return cmp.Or(m.baseURL, "https://api.openai.com/v1")
}

func serviceOrigin(address, scheme string) string {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Scheme != scheme && u.Scheme != scheme+"s") {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}

func (m textModel) check() error {
	switch m.protocol {
	case "openai_chat", "openai_responses", "anthropic_messages":
	default:
		return errors.New("请选择支持的文字模型协议。")
	}
	if serviceOrigin(m.rootURL(), "http") == "" {
		return errors.New("请填写以 https:// 或 http:// 开头的文字服务根地址，不要附加账号或查询参数。")
	}
	if m.key != "" && m.name == "" {
		return errors.New("请填写文字模型名称。")
	}
	return nil
}

func (v speech) check() error {
	if serviceOrigin(v.endpoint, "ws") == "" {
		return errors.New("请填写以 wss:// 或 ws:// 开头的语音服务地址，不要附加账号或查询参数。")
	}
	if v.silence < 200 || v.silence > 6000 {
		return errors.New("停顿时间请填写 200 到 6000 之间的整数，单位为毫秒。")
	}
	return nil
}

func (s *server) loadServices(ctx context.Context) error {
	var c services
	err := s.db.QueryRow(ctx, `SELECT llm_protocol, llm_base_url, llm_model, llm_api_key,
		dashscope_api_key, speech_ws_url, asr_model, asr_silence_ms, tts_model, tts_voice
		FROM interview_services WHERE singleton`).Scan(
		&c.model.protocol, &c.model.baseURL, &c.model.name, &c.model.key,
		&c.voice.key, &c.voice.endpoint, &c.voice.asr, &c.voice.silence, &c.voice.tts, &c.voice.voice)
	if errors.Is(err, pgx.ErrNoRows) {
		// 未在后台保存过的旧部署仍读取原来的环境变量。主动清空密钥后不会重新启用。
		c = readServices(func(name string) string { return os.Getenv(strings.ToUpper(name)) })
	} else if err != nil {
		return err
	}
	defaults := readServices(func(string) string { return "" })
	if err := c.model.check(); err != nil {
		c.notice = "文字服务暂未启用。" + err.Error()
		c.model = defaults.model
	}
	if err := c.voice.check(); err != nil {
		c.notice += "语音服务暂未启用。" + err.Error()
		c.voice = defaults.voice
	}
	s.services = c
	s.changed = make(chan struct{})
	return nil
}

func (s *server) saveServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := r.ParseForm(); err != nil {
		problem(w, 400, "无法读取设置，请重新提交。")
		return
	}
	c := readServices(r.PostForm.Get)
	s.serviceMu.Lock()
	defer s.serviceMu.Unlock()
	if r.PostForm.Get("clear_llm_key") != "" {
		c.model.key = ""
	} else if c.model.key == "" && s.model.key != "" {
		if serviceOrigin(c.model.rootURL(), "http") != serviceOrigin(s.model.rootURL(), "http") {
			problem(w, 400, "文字服务地址已更换，请填写新服务的密钥。")
			return
		}
		c.model.key = s.model.key
	}
	if r.PostForm.Get("clear_speech_key") != "" {
		c.voice.key = ""
	} else if c.voice.key == "" && s.voice.key != "" {
		if serviceOrigin(c.voice.endpoint, "ws") != serviceOrigin(s.voice.endpoint, "ws") {
			problem(w, 400, "语音服务地址已更换，请填写新服务的密钥。")
			return
		}
		c.voice.key = s.voice.key
	}
	if err := c.model.check(); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if err := c.voice.check(); err != nil {
		problem(w, 400, err.Error())
		return
	}
	_, err := s.db.Exec(r.Context(), `INSERT INTO interview_services
		(llm_protocol, llm_base_url, llm_model, llm_api_key, dashscope_api_key,
		 speech_ws_url, asr_model, asr_silence_ms, tts_model, tts_voice)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (singleton) DO UPDATE SET
		(llm_protocol, llm_base_url, llm_model, llm_api_key, dashscope_api_key,
		 speech_ws_url, asr_model, asr_silence_ms, tts_model, tts_voice)
		= ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		c.model.protocol, c.model.baseURL, c.model.name, c.model.key,
		c.voice.key, c.voice.endpoint, c.voice.asr, c.voice.silence, c.voice.tts, c.voice.voice)
	if err != nil {
		internalError(w, err)
		return
	}
	s.services = c
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
	w.WriteHeader(http.StatusNoContent)
}

func (c services) capabilities() map[string]any {
	ai, speech := c.model.key != "", c.voice.key != ""
	return map[string]any{"ai": ai, "speech": speech, "call": ai && speech}
}

// 手机只接收可用功能，不接收模型配置。等待期间不占用数据库连接。
func (s *server) watchServices(w http.ResponseWriter, r *http.Request, _ int64) {
	s.serviceMu.Lock()
	c, changed := s.services, s.changed
	s.serviceMu.Unlock()
	q := r.URL.Query()
	if q.Get("ai") == strconv.FormatBool(c.model.key != "") && q.Get("speech") == strconv.FormatBool(c.voice.key != "") {
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-time.After(25 * time.Second):
		}
		c = s.currentServices()
	}
	send(w, 200, c.capabilities())
}
