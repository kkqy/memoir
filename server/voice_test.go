package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// 本机同时扮演文字模型、实时识别和语音合成服务。用第一帧标记一段预设的话。
func simulatedModels(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.URL.Path == "/chat/completions" {
			input, _ := io.ReadAll(r.Body)
			answer := "那一宿您还记得什么？"
			if bytes.Contains(input, []byte("对方现在说：一宿硬座")) {
				answer = "那一宿您还记得什么？\n【乘车】我坐了一宿硬座。"
			}
			if bytes.Contains(input, []byte("对方现在说：我再补充一句")) {
				if !bytes.Contains(input, []byte("【乘车】我坐了一宿硬座。")) {
					t.Error("同一次通话中没有使用刚刚整理好的记忆")
				}
				answer = "您带了什么？\n【聊】"
			}
			if bytes.Contains(input, []byte("声音中断")) {
				answer = "谁在车站等您？"
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, answer)
			return
		}
		if r.Header.Get("Authorization") != "Bearer voice-key" {
			t.Error("语音密钥未正确传递")
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		model := r.URL.Query().Get("model")
		var first struct {
			Type    string
			Session struct {
				SampleRate int `json:"sample_rate"`
				VAD        *struct {
					Silence int `json:"silence_duration_ms"`
				} `json:"turn_detection"`
			}
		}
		if wsjson.Read(ctx, ws, &first) != nil || first.Type != "session.update" {
			t.Error("缺少会话设置")
			return
		}
		if (model == "asr" && first.Session.SampleRate != 16000) || (model == "tts" && first.Session.SampleRate != 24000) {
			t.Error("采样率不匹配")
		}
		note := first.Session.VAD == nil
		if !note && first.Session.VAD.Silence != 1200 {
			t.Error("断句时间有误")
		}
		write := func(e speechEvent) { wsjson.Write(ctx, ws, e) }
		write(speechEvent{Type: "session.updated"})
		const completed = "conversation.item.input_audio_transcription.completed"
		var last byte
		var question string
		var sample []byte
		for {
			var cmd struct {
				Type, Text string
				Audio      []byte
			}
			if err := wsjson.Read(ctx, ws, &cmd); err != nil {
				return
			}
			switch cmd.Type {
			case "input_audio_buffer.append":
				if len(cmd.Audio) == 3200 && model == "asr" && !note {
					sample = append(sample, cmd.Audio...)
					if len(sample) >= len(rehearsalPCM) {
						if !bytes.HasPrefix(sample, rehearsalPCM) {
							t.Error("试访没有使用内置样音")
						}
						write(speechEvent{Type: completed, Item: "sample", Transcript: rehearsalLine})
					}
					continue
				}
				if model != "asr" || len(cmd.Audio) != 2 {
					t.Error("没有收到正确的音频帧")
					return
				}
				last = cmd.Audio[0]
				if note {
					continue
				}
				item := fmt.Sprintf("i%d", last)
				write(speechEvent{Type: "input_audio_buffer.speech_started", Item: item})
				write(speechEvent{Type: "conversation.item.input_audio_transcription.text", Text: "临时", Stash: "内容", Item: item})
				if last != 4 {
					line := map[byte]string{1: "一宿硬座", 2: "我再补充一句", 3: "声音中断"}[last]
					write(speechEvent{Type: completed, Item: item, Transcript: line})
				}
			case "input_audio_buffer.commit":
				if !note || last == 0 {
					t.Error("手动提交顺序有误")
				}
				write(speechEvent{Type: completed, Transcript: "先校对这句话"})
			case "input_text_buffer.append":
				question = cmd.Text
			case "input_text_buffer.commit":
				if model != "tts" || question == "" || strings.Contains(question, "【") {
					t.Error("没有正确提交合成文本")
				}
				if question == "谁在车站等您？" {
					// 合成服务提前结束，无音频可播放的提问不能进入记忆。
					write(speechEvent{Type: "response.done"})
					continue
				}
				write(speechEvent{Type: "response.audio.delta", Delta: []byte{83, 0, 84, 0}})
				write(speechEvent{Type: "response.done"})
			case "session.finish":
				if model == "asr" && last == 4 {
					write(speechEvent{Type: completed, Item: "i4", Transcript: "最后一句"})
				}
				write(speechEvent{Type: "session.finished"})
				return
			}
		}
	}))
}

func TestRehearsalUsesOnlySample(t *testing.T) {
	upstream := simulatedModels(t)
	defer upstream.Close()
	// 故意不接数据库，服务自测应当独立于用户、书籍和历史记录。
	s := &server{config: config{username: "admin", password: "sample"}}
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL, key: "model-key", name: "test"}
	s.voice = speech{key: "voice-key", endpoint: "ws" + strings.TrimPrefix(upstream.URL, "http"), asr: "asr", tts: "tts", silence: 1200, voice: "Cherry"}
	h := s.routes()
	post := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/admin/rehearsal", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post(nil); w.Code != http.StatusSeeOther {
		t.Fatal("未登录也能调用试访")
	}
	login := httptest.NewRequestWithContext(t.Context(), "POST", "/admin/login", strings.NewReader("username=admin&password=sample"))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	cookie := w.Result().Cookies()[0]
	w = post(cookie)
	var out rehearsalResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || out.Transcript != rehearsalLine || out.Reply != "那一宿您还记得什么？" {
		t.Fatalf("试访失败，状态 %d，错误 %v，%s", w.Code, err, out.Error)
	}
	if len(out.Audio) != 48 || string(out.Audio[:4]) != "RIFF" || binary.LittleEndian.Uint32(out.Audio[24:]) != 24000 ||
		binary.LittleEndian.Uint32(out.Audio[40:]) != 4 || !bytes.Equal(out.Audio[44:], []byte{83, 0, 84, 0}) {
		t.Fatal("合成语音的 WAV 封装不正确")
	}
	s.voice.key = ""
	w = post(cookie)
	if w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte(`"audio"`)) || bytes.Contains(w.Body.Bytes(), []byte(`"transcript"`)) {
		t.Fatalf("仅配置文字时也返回了语音结果 %s", w.Body)
	}
	s.model.key = ""
	if w := post(cookie); w.Code != 503 {
		t.Error("未配置模型时仍可以试访")
	}
}

func TestVoiceLifecycle(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	upstream := simulatedModels(t)
	defer upstream.Close()
	s.voice = speech{key: "voice-key", endpoint: "ws" + strings.TrimPrefix(upstream.URL, "http"), asr: "asr", tts: "tts", silence: 1200, voice: "Cherry"}
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL, key: "model-key", name: "test"}
	h := s.routes()
	api := httptest.NewServer(h)
	defer api.Close()
	path := fmt.Sprintf("/api/books/%d", bid)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	connect := func(mode string) *websocket.Conn {
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(api.URL, "http")+path+"/voice?mode="+mode,
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + code}}})
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	ws := connect("note")
	defer ws.CloseNow()
	receive := func(kind string) control {
		t.Helper()
		var c control
		if err := wsjson.Read(ctx, ws, &c); err != nil {
			t.Fatalf("等待 %s 时出错 %v", kind, err)
		}
		if c.Type != kind {
			t.Fatalf("应收到 %s，实际为 %+v", kind, c)
		}
		return c
	}
	frame := func(id byte) {
		if err := ws.Write(ctx, websocket.MessageBinary, []byte{id, 0}); err != nil {
			t.Fatal(err)
		}
	}
	command := func(kind string, id int64) {
		if err := wsjson.Write(ctx, ws, control{Type: kind, Turn: id}); err != nil {
			t.Fatal(err)
		}
	}
	receive("ready")
	frame(1)
	command("finish", 0)
	if receive("transcript").Text != "先校对这句话" {
		t.Fatal("未收到待校对文字")
	}
	receive("ended")
	ws.Close(websocket.StatusNormalClosure, "")
	if bytes.Contains(request(t, h, code, "GET", path, nil, 200), []byte("先校对")) {
		t.Fatal("未发送的语音输入已入库")
	}

	ws = connect("call")
	defer ws.CloseNow()
	receive("ready")
	// 后台停用服务后，新通话应当关闭，已接通的通话仍能完成后续识别和播报。
	login := url.Values{"username": {s.username}, "password": {s.password}}
	cookie := adminForm(t, h, "/admin/login", login, nil).Result().Cookies()[0]
	off := url.Values{"clear_llm_key": {"on"}, "clear_speech_key": {"on"}}
	if w := adminForm(t, h, "/admin/services", off, cookie); w.Code != http.StatusNoContent {
		t.Fatal(w.Body)
	}
	request(t, h, code, "GET", path+"/voice?mode=call", nil, 503)
	var previous int64
	for id := byte(1); id <= 4; id++ {
		frame(id)
		receive("speaking")
		if id == 2 {
			command("played", previous)
		}
		if receive("partial").Text != "临时内容" {
			t.Fatal("字幕缺少预识别后缀")
		}
		if id == 4 {
			command("finish", 0)
			if receive("transcript").Text != "最后一句" {
				t.Fatal("丢失挂断前的讲述")
			}
			break
		}
		turn := receive("transcript").Turn
		if turn == 0 || receive("question").Turn != turn {
			t.Fatal("回复和提问的轮次不匹配")
		}
		if id == 3 {
			receive("notice")
			continue
		}
		kind, data, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || !bytes.Equal(data, []byte{83, 0, 84, 0}) {
			t.Fatalf("下行音频有误 %v %v", data, err)
		}
		if receive("audio_end").Turn != turn {
			t.Fatal("音频轮次有误")
		}
		if id == 1 {
			previous = turn
		} else {
			command("played", turn)
		}
	}
	receive("ended")
	ws.Close(websocket.StatusNormalClosure, "")
	var data struct{ Entries []entry }
	if err := json.Unmarshal(request(t, h, code, "GET", path, nil, 200), &data); err != nil {
		t.Fatal(err)
	}
	expected := []string{"一宿硬座", "我再补充一句", "您带了什么？", "声音中断", "最后一句"}
	if len(data.Entries) != len(expected) {
		t.Fatalf("保存了未播完的提问或漏存讲述，%+v", data.Entries)
	}
	for i, e := range data.Entries {
		if e.Body != expected[i] || e.Selected {
			t.Fatalf("第 %d 条记录不正确 %+v", i, e)
		}
	}
}
