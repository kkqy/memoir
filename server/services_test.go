package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestServiceSettings(t *testing.T) {
	s := database(t)
	code, _ := trial(t, s)
	if err := s.loadServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.model.key != "" || s.voice.key != "" || s.model.name != "" || s.model.protocol != "openai_chat" || s.voice.silence != 1200 {
		t.Fatal("未在后台保存设置时应显示默认值且不启用任何服务")
	}
	h := s.routes()
	login := url.Values{"username": {s.username}, "password": {s.password}}
	cookie := adminForm(t, h, "/admin/login", login, nil).Result().Cookies()[0]
	overview := func() string {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		html := w.Body.String()
		if strings.Contains(html, "sample-model-key") || strings.Contains(html, "sample-speech-key") || strings.Contains(html, "new-secret") {
			t.Fatal("管理页回传了密钥")
		}
		return html
	}
	const path = "/admin/services"
	first := url.Values{
		"llm_model": {"原有模型"}, "llm_api_key": {"sample-model-key"},
		"dashscope_api_key": {"sample-speech-key"}, "asr_silence_ms": {"1800"},
	}
	if w := adminForm(t, h, path, first, nil); w.Code != 303 {
		t.Fatal("未登录也能修改配置")
	}
	if w := adminForm(t, h, path, first, cookie); w.Code != 204 || !strings.Contains(overview(), "原有模型") || s.voice.silence != 1800 {
		t.Fatal("首次在后台保存的配置没有生效")
	}
	form := url.Values{"llm_protocol": {"openai_responses"}, "llm_model": {"新模型"}, "llm_reasoning_effort": {"medium"}, "asr_silence_ms": {"1900"}, "tts_voice": {"新音色"}}
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	saved := s.currentServices()
	if saved.model.key != "sample-model-key" || saved.model.effort != "medium" || saved.voice.key != "sample-speech-key" ||
		saved.voice.silence != 1900 || saved.voice.voice != "新音色" || !strings.Contains(overview(), "新模型") {
		t.Fatal("保存新设置时丢失了留空的密钥或没有即时刷新")
	}
	unsupported := url.Values{"llm_protocol": {"anthropic_messages"}, "llm_model": {"demo"}, "llm_api_key": {"new-secret"}, "llm_reasoning_effort": {"minimal"}}
	if w := adminForm(t, h, path, unsupported, cookie); w.Code != 400 || saved != s.currentServices() {
		t.Fatal("接受了 Messages 不支持的思考等级")
	}
	for field, value := range map[string]string{
		"llm_protocol": "unknown", "llm_base_url": "https://another.example", "llm_model": "",
		"speech_ws_url": "wss://another.example", "asr_silence_ms": "5秒", "llm_reasoning_effort": "maybe",
	} {
		bad := url.Values{}
		bad.Set("llm_model", "无效配置")
		bad.Set(field, value)
		if w := adminForm(t, h, path, bad, cookie); w.Code != 400 || saved != s.currentServices() {
			t.Fatalf("%s 无效时仍然改变了配置", field)
		}
	}
	restart := &server{db: s.db}
	if err := restart.loadServices(t.Context()); err != nil || restart.currentServices() != saved {
		t.Fatalf("重启后没有使用后台保存的设置 %v", err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new-secret" || r.URL.Path != "/v1/chat/completions" {
			t.Error("没有按新配置请求模型")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"下车的时候，谁来接您了？"}}]}`)
	}))
	defer upstream.Close()
	form.Set("llm_protocol", "openai_chat")
	form.Set("llm_base_url", upstream.URL+"/v1/")
	form.Set("llm_api_key", "new-secret")
	form.Set("clear_speech_key", "on")
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	if w := adminForm(t, h, "/admin/rehearsal", nil, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "谁来接您") {
		t.Fatal("已启动的试访入口没有使用新模型")
	}
	overview()
	var state map[string]bool
	raw := request(t, h, code, "GET", "/api/books/services?ai=true&speech=true", nil, 200)
	if err := json.Unmarshal(raw, &state); err != nil || len(state) != 3 || !state["ai"] || state["speech"] || state["call"] {
		t.Fatal("手机未收到关闭语音后的功能状态")
	}
	form.Set("clear_llm_key", "on")
	form.Del("llm_api_key")
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	if err := restart.loadServices(t.Context()); err != nil || restart.model.key != "" || restart.voice.key != "" {
		t.Fatal("已清除的密钥在重启后重新启用")
	}
}

func TestModelSelection(t *testing.T) {
	s := &server{config: config{username: "editor", password: "test-only"}}
	h := s.routes()
	cookie := adminForm(t, h, "/admin/login", url.Values{"username": {s.username}, "password": {s.password}}, nil).Result().Cookies()[0]
	const path = "/admin/models"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			t.Errorf("获取模型的请求地址不正确 %s", r.URL)
		}
		switch {
		case r.Header.Get("Authorization") == "Bearer saved":
			fmt.Fprint(w, `{"data":[{"id":"z"},{"id":"a"},{"id":"a"},{"id":" "}]}`)
		case r.Header.Get("x-api-key") == "fresh" && r.Header.Get("anthropic-version") == "2023-06-01":
			if r.URL.Query().Get("after_id") == "a+b" {
				fmt.Fprint(w, `{"data":[{"id":"c"}],"has_more":false}`)
			} else {
				fmt.Fprint(w, `{"data":[{"id":"a+b"}],"has_more":true,"last_id":"a+b"}`)
			}
		default:
			http.Error(w, "密钥错误，不能转发此消息", 403)
		}
	}))
	defer upstream.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL + "/v1", name: "current", key: "saved"}
	before := s.currentServices()
	form := url.Values{"llm_protocol": {"openai_responses"}, "llm_base_url": {upstream.URL + "/v1/"}}
	if w := adminForm(t, h, path, form, nil); w.Code != 303 {
		t.Fatal("未登录能获取模型")
	}
	check := func(want string) {
		t.Helper()
		w := adminForm(t, h, path, form, cookie)
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("模型列表错误 %d %s", w.Code, w.Body)
		}
	}
	check(`{"models":["a","z"]}`)
	form.Set("llm_protocol", "anthropic_messages")
	form.Set("llm_api_key", "fresh")
	check(`{"models":["a+b","c"]}`)
	form.Set("llm_api_key", "wrong")
	if w := adminForm(t, h, path, form, cookie); w.Code != 502 || strings.Contains(w.Body.String(), "不能转发") {
		t.Fatal("获取失败时返回了服务商的原始错误")
	}
	form.Del("llm_api_key")
	form.Set("clear_llm_key", "on")
	if w := adminForm(t, h, path, form, cookie); w.Code != 400 {
		t.Fatal("要求清空密钥时仍使用了原密钥")
	}
	form.Del("clear_llm_key")
	form.Set("llm_base_url", "https://another.example/v1")
	if w := adminForm(t, h, path, form, cookie); w.Code != 400 || s.currentServices() != before {
		t.Fatal("跨域使用了原密钥，或获取模型时修改了配置")
	}
}

func TestWaitingForServices(t *testing.T) {
	s := database(t)
	code, _ := trial(t, s)
	if err := s.loadServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := s.routes()
	request(t, h, "", "GET", "/api/books/services", nil, 401)
	done := make(chan *httptest.ResponseRecorder, 1)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/books/services?ai=false&speech=false", nil)
	r.Header.Set("Authorization", "Bearer "+code)
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		done <- w
	}()
	login := url.Values{"username": {s.username}, "password": {s.password}}
	cookie := adminForm(t, h, "/admin/login", login, nil).Result().Cookies()[0]
	w := adminForm(t, h, "/admin/services", url.Values{"dashscope_api_key": {"test-secret"}}, cookie)
	if w.Code != 204 {
		t.Fatal(w.Body)
	}
	select {
	case w := <-done:
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"speech":true`) || strings.Contains(w.Body.String(), "test-secret") {
			t.Fatal("开通语音后手机没有收到功能变更")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("已保存设置但未唤醒等待中的手机请求")
	}
}
