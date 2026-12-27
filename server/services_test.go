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
	t.Setenv("LLM_PROTOCOL", "openai_chat")
	t.Setenv("LLM_BASE_URL", "")
	t.Setenv("LLM_MODEL", "原有模型")
	t.Setenv("LLM_API_KEY", "legacy-model-key")
	t.Setenv("DASHSCOPE_API_KEY", "legacy-speech-key")
	t.Setenv("SPEECH_WS_URL", "")
	t.Setenv("ASR_SILENCE_MS", "1800")
	if err := s.loadServices(t.Context()); err != nil {
		t.Fatal(err)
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
		if strings.Contains(html, "legacy-model-key") || strings.Contains(html, "legacy-speech-key") || strings.Contains(html, "new-secret") {
			t.Fatal("管理页回传了密钥")
		}
		return html
	}
	if !strings.Contains(overview(), "原有模型") || s.voice.silence != 1800 {
		t.Fatal("升级后没有使用原环境配置")
	}
	const path = "/admin/services"
	form := url.Values{"llm_protocol": {"openai_responses"}, "llm_model": {"新模型"}, "asr_silence_ms": {"1900"}, "tts_voice": {"新音色"}}
	if w := adminForm(t, h, path, form, nil); w.Code != 303 {
		t.Fatal("未登录也能修改配置")
	}
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	saved := s.currentServices()
	if saved.model.key != "legacy-model-key" || saved.voice.key != "legacy-speech-key" ||
		saved.voice.silence != 1900 || saved.voice.voice != "新音色" || !strings.Contains(overview(), "新模型") {
		t.Fatal("保存新设置时丢失了留空的密钥或没有即时刷新")
	}
	for field, value := range map[string]string{
		"llm_protocol": "unknown", "llm_base_url": "https://another.example", "llm_model": "",
		"speech_ws_url": "wss://another.example", "asr_silence_ms": "5秒",
	} {
		bad := url.Values{}
		bad.Set("llm_model", "无效配置")
		bad.Set(field, value)
		if w := adminForm(t, h, path, bad, cookie); w.Code != 400 || saved != s.currentServices() {
			t.Fatalf("%s 无效时仍然改变了配置", field)
		}
	}
	restart := &server{db: s.db}
	t.Setenv("LLM_PROTOCOL", "旧变量已过期")
	if err := restart.loadServices(t.Context()); err != nil || restart.currentServices() != saved {
		t.Fatalf("重启后误用旧环境或错误设置 %v", err)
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
	t.Setenv("LLM_PROTOCOL", "openai_chat")
	if err := restart.loadServices(t.Context()); err != nil || restart.model.key != "" || restart.voice.key != "" {
		t.Fatal("已清除的密钥在重启后重新启用")
	}
}

func TestInvalidLegacyService(t *testing.T) {
	s := database(t)
	t.Setenv("ADMIN_USERNAME", "管理员")
	t.Setenv("ADMIN_PASSWORD", "temporary")
	t.Setenv("ASR_SILENCE_MS", "100")
	t.Setenv("LLM_PROTOCOL", "anthropic_messages")
	t.Setenv("LLM_BASE_URL", "")
	t.Setenv("LLM_MODEL", "模型")
	t.Setenv("LLM_API_KEY", "test-key")
	t.Setenv("DASHSCOPE_API_KEY", "voice-key")
	if _, err := settings(); err != nil {
		t.Fatal(err)
	}
	if err := s.loadServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.model.key == "" || s.model.rootURL() != "https://api.anthropic.com/v1" || s.voice.key != "" || s.notice == "" {
		t.Fatal("旧语音配置不合法时应保留文字服务，并在后台提示")
	}
}

func TestWaitingForServices(t *testing.T) {
	s := database(t)
	code, _ := trial(t, s)
	s.changed = make(chan struct{})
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
