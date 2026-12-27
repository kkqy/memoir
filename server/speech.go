package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// 百炼负责识别、断句和合成。供应商事件及密钥只在服务端使用。
type speech struct {
	key, endpoint, asr, tts, voice string
	silence                        int
}

type speechEvent struct {
	Type       string `json:"type"`
	Item       string `json:"item_id"`
	Text       string `json:"text"`
	Stash      string `json:"stash"`
	Transcript string `json:"transcript"`
	Delta      []byte `json:"delta"`
	Response   struct {
		Status string `json:"status"`
	} `json:"response"`
}

func push(ctx context.Context, ws *websocket.Conn, kind string, fields map[string]any) error {
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["type"] = kind
	fields["event_id"] = "event_" + rand.Text()
	return wsjson.Write(ctx, ws, fields)
}

func (v speech) connect(ctx context.Context, model string, session map[string]any) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint, err := url.Parse(v.endpoint)
	if err != nil {
		return nil, err
	}
	query := endpoint.Query()
	query.Set("model", model)
	endpoint.RawQuery = query.Encode()
	ws, _, err := websocket.Dial(ctx, endpoint.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + v.key}},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(4 << 20)
	err = push(ctx, ws, "session.update", map[string]any{"session": session})
	for err == nil {
		var event speechEvent
		err = wsjson.Read(ctx, ws, &event)
		switch event.Type {
		case "session.updated":
			return ws, nil
		case "error":
			err = errors.New("语音服务未接受会话配置")
		}
	}
	ws.CloseNow()
	return nil, err
}

// 访谈层只关心开始讲话、临时字幕、最终文字和结束，无需理解供应商的事件名。
type recognition struct {
	ws     *websocket.Conn
	manual bool
}

type utterance struct {
	kind, item, text string
}

func (v speech) recognize(ctx context.Context, note bool) (recognition, error) {
	session := map[string]any{
		"input_audio_format": "pcm", "sample_rate": 16000,
		"input_audio_transcription": map[string]string{"language": "zh"},
		"turn_detection":            nil,
	}
	if !note {
		session["turn_detection"] = map[string]any{"type": "server_vad", "threshold": 0.0, "silence_duration_ms": v.silence}
	}
	ws, err := v.connect(ctx, v.asr, session)
	return recognition{ws: ws, manual: note}, err
}

func (a recognition) audio(ctx context.Context, audio []byte) error {
	return push(ctx, a.ws, "input_audio_buffer.append", map[string]any{"audio": base64.StdEncoding.EncodeToString(audio)})
}

func (a recognition) finish(ctx context.Context) error {
	if a.manual {
		if err := push(ctx, a.ws, "input_audio_buffer.commit", nil); err != nil {
			return err
		}
	}
	return push(ctx, a.ws, "session.finish", nil)
}

func (a recognition) listen(ctx context.Context, events chan<- utterance) {
	defer close(events)
	for {
		var e speechEvent
		if err := wsjson.Read(ctx, a.ws, &e); err != nil {
			return
		}
		u := utterance{item: e.Item}
		switch e.Type {
		case "input_audio_buffer.speech_started":
			u.kind = "speaking"
		case "conversation.item.input_audio_transcription.text":
			u.kind, u.text = "partial", e.Text+e.Stash
		case "conversation.item.input_audio_transcription.completed":
			u.kind, u.text = "transcript", e.Transcript
		case "session.finished":
			u.kind = "ended"
		case "error", "conversation.item.input_audio_transcription.failed":
			u.kind = "error"
		default:
			continue
		}
		select {
		case events <- u:
		case <-ctx.Done():
			return
		}
	}
}

func (v speech) speak(ctx context.Context, text string, chunk func([]byte) error) error {
	ws, err := v.connect(ctx, v.tts, map[string]any{
		"mode": "commit", "voice": v.voice, "response_format": "pcm", "sample_rate": 24000, "language_type": "Chinese",
	})
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	if err := push(ctx, ws, "input_text_buffer.append", map[string]any{"text": text}); err != nil {
		return err
	}
	if err := push(ctx, ws, "input_text_buffer.commit", nil); err != nil {
		return err
	}
	hasAudio := false
	for {
		var event speechEvent
		if err := wsjson.Read(ctx, ws, &event); err != nil {
			return err
		}
		switch event.Type {
		case "response.audio.delta":
			if len(event.Delta) == 0 {
				continue
			}
			hasAudio = true
			if err := chunk(event.Delta); err != nil {
				return err
			}
		case "response.done":
			if !hasAudio || (event.Response.Status != "" && event.Response.Status != "completed") {
				return errors.New("未收到完整的合成语音")
			}
			return push(ctx, ws, "session.finish", nil)
		case "error":
			return errors.New("语音合成失败")
		}
	}
}
