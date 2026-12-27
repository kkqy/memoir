package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type control struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Turn int64  `json:"turn,omitzero"`
}

type audioReply struct {
	question chatReply
	samples  []byte
	err      error
}

// 每轮使用独立通道。讲述者插话时只需取消这一轮，旧音频不会排到新一轮后面。
func (s *server) answer(ctx context.Context, b book, turn int64, c services, out chan<- audioReply) {
	defer close(out)
	emit := func(v audioReply) error {
		select {
		case out <- v:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	question, err := s.ask(ctx, b, turn, nil, c.model)
	if err == nil {
		if emit(audioReply{question: question}) != nil {
			return
		}
		err = c.voice.speak(ctx, question.text, func(chunk []byte) error {
			return emit(audioReply{samples: chunk})
		})
	}
	emit(audioReply{err: err})
}

func (s *server) conversation(w http.ResponseWriter, r *http.Request, b book) {
	mode := r.URL.Query().Get("mode")
	if mode != "note" && mode != "call" {
		problem(w, 400, "请选择语音输入或通话。")
		return
	}
	note := mode == "note"
	c := s.currentServices()
	if c.voice.key == "" || (!note && c.model.key == "") {
		problem(w, 503, "语音服务尚未启用。")
		return
	}
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer client.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	write := func(kind, text string, turn int64) bool {
		return wsjson.Write(ctx, client, control{Type: kind, Text: text, Turn: turn}) == nil
	}
	asr, err := c.voice.recognize(ctx, note)
	if err != nil {
		write("error", "语音识别服务暂时无法连接。", 0)
		return
	}
	defer asr.ws.CloseNow()

	// 持续上传麦克风数据。上行独立于模型生成与下行播报。
	commands := make(chan control)
	go func() {
		defer close(commands)
		for {
			kind, data, err := client.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				if err := asr.audio(ctx, data); err != nil {
					return
				}
				continue
			}
			var cmd control
			if json.Unmarshal(data, &cmd) != nil {
				return
			}
			select {
			case commands <- cmd:
			case <-ctx.Done():
				return
			}
			if cmd.Type == "finish" {
				return
			}
		}
	}()
	events := make(chan utterance)
	go asr.listen(ctx, events)

	var replying chan audioReply
	var stop context.CancelFunc
	var turn int64
	var pending chatReply
	var latestItem string
	var ending, spoken bool
	interrupt := func() {
		if stop != nil {
			stop()
			stop = nil
		}
		replying = nil
		pending = chatReply{}
		spoken = false
	}
	defer interrupt()
	if !write("ready", "", 0) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case cmd, ok := <-commands:
			if !ok {
				return
			}
			switch cmd.Type {
			case "finish":
				ending = true
				commands = nil
				interrupt()
				// 手动录音显式提交，通话则让服务商在结束前送回最后一句。
				if asr.finish(ctx) != nil {
					return
				}
			case "played":
				if cmd.Turn == turn && spoken && pending.text != "" {
					if err := s.keepReply(ctx, b.ID, pending); err != nil {
						write("error", "未能保存这次提问。", 0)
						return
					}
					pending = chatReply{}
				}
			}
		case e, ok := <-events:
			if !ok {
				write("error", "语音连接已断开。", 0)
				return
			}
			switch e.kind {
			case "speaking":
				latestItem = e.item
				interrupt()
				if !write("speaking", "", 0) {
					return
				}
			case "partial":
				if !write("partial", e.text, 0) {
					return
				}
			case "transcript":
				text := strings.TrimSpace(e.text)
				if text == "" {
					continue
				}
				if note {
					// 语音输入先让讲述者校对，主动发送后才入库。
					if !write("transcript", text, 0) {
						return
					}
					continue
				}
				id, err := s.add(ctx, b.ID, "voice", text, nil)
				if err != nil {
					write("error", "未能保存这句讲述。", 0)
					return
				}
				if !write("transcript", text, id) {
					return
				}
				if ending || (latestItem != "" && e.item != latestItem) {
					continue
				}
				interrupt()
				turn = id
				replyCtx, cancelReply := context.WithTimeout(ctx, 90*time.Second)
				stop = cancelReply
				replying = make(chan audioReply)
				go s.answer(replyCtx, b, id, c, replying)
			case "ended":
				write("ended", "", 0)
				client.Close(websocket.StatusNormalClosure, "")
				return
			case "error":
				write("error", "未能识别语音，请重新连接。", 0)
				return
			}
		case part, ok := <-replying:
			switch {
			case !ok || part.err != nil:
				interrupt()
				if !write("notice", "这段讲述已保存，暂时无法语音回应。", turn) {
					return
				}
			case part.question.text != "":
				pending = part.question
				if !write("question", pending.text, turn) {
					return
				}
			case part.samples != nil:
				if err := client.Write(ctx, websocket.MessageBinary, part.samples); err != nil {
					return
				}
			default:
				replying = nil
				spoken = true
				if !write("audio_end", "", turn) {
					return
				}
			}
		}
	}
}
