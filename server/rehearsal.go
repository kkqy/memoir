package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"net/http"
	"strings"
	"time"
)

// 内置普通话合成样音，16 kHz、单声道、16 位小端。与任何用户记录无关。
//
//go:embed sample/续聊.pcm
var rehearsalPCM []byte

const rehearsalLine = "今天再讲讲去武汉那回。"
const rehearsalNotes = "一九八三年去武汉考试。一九八四年九月，爸送我去武汉报到。"

type rehearsalResult struct {
	Transcript    string `json:"transcript,omitempty"`
	Reply         string `json:"reply,omitempty"`
	Audio         []byte `json:"audio,omitempty"`
	RecognitionMS int64  `json:"recognition_ms"`
	ReplyMS       int64  `json:"reply_ms"`
	FirstAudioMS  int64  `json:"first_audio_ms"`
	Error         string `json:"error,omitempty"`
}

// 按真实语速送入固定样音，留出断句时间。识别耗时从最后一帧样音算起。
func (v speech) tryRecognition(ctx context.Context) (string, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	asr, err := v.recognize(ctx, false)
	if err != nil {
		return "", 0, err
	}
	defer asr.ws.CloseNow()
	events := make(chan utterance)
	go asr.listen(ctx, events)

	const frame = 3200 // 100 毫秒
	audio := make([]byte, len(rehearsalPCM)+(v.silence+500)*32)
	copy(audio, rehearsalPCM)
	clock := time.NewTicker(100 * time.Millisecond)
	defer clock.Stop()
	var ended time.Time
	pos := 0
	for {
		select {
		case <-ctx.Done():
			return "", 0, ctx.Err()
		case <-clock.C:
			next := min(pos+frame, len(audio))
			if err := asr.audio(ctx, audio[pos:next]); err != nil {
				return "", 0, err
			}
			if pos < len(rehearsalPCM) && next >= len(rehearsalPCM) {
				ended = time.Now()
			}
			pos = next
			if pos == len(audio) {
				clock.Stop()
				if err := asr.finish(ctx); err != nil {
					return "", 0, err
				}
			}
		case e, ok := <-events:
			if !ok || e.kind == "error" || e.kind == "ended" {
				return "", 0, errors.New("样音转写失败")
			}
			if e.kind == "transcript" && strings.TrimSpace(e.text) != "" {
				var ms int64
				if !ended.IsZero() {
					ms = time.Since(ended).Milliseconds()
				}
				return strings.TrimSpace(e.text), ms, nil
			}
		}
	}
}

// 把与手机相同的 24 kHz 单声道 PCM 封装成浏览器可以播放的 WAV。
func speechWAV(pcm []byte) []byte {
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	binary.Write(&wav, binary.LittleEndian, uint32(36+len(pcm)))
	wav.WriteString("WAVEfmt ")
	binary.Write(&wav, binary.LittleEndian, uint32(16))
	binary.Write(&wav, binary.LittleEndian, []uint16{1, 1})
	binary.Write(&wav, binary.LittleEndian, []uint32{24000, 48000})
	binary.Write(&wav, binary.LittleEndian, []uint16{2, 16})
	wav.WriteString("data")
	binary.Write(&wav, binary.LittleEndian, uint32(len(pcm)))
	wav.Write(pcm)
	return wav.Bytes()
}

// 仅管理员主动点按时执行。按已配置的能力试用，全程不读取或保存家庭资料。
func (s *server) rehearsal(w http.ResponseWriter, r *http.Request) {
	c := s.currentServices()
	w.Header().Set("Cache-Control", "no-store")
	if c.voice.key == "" && c.model.key == "" {
		problem(w, 503, "请先配置文字或语音服务。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	var out rehearsalResult
	var err error
	line := rehearsalLine
	if c.voice.key != "" {
		out.Transcript, out.RecognitionMS, err = c.voice.tryRecognition(ctx)
		if err != nil {
			out.Error = "样音没有转写成功，请检查语音识别配置和服务权限。"
			send(w, 502, out)
			return
		}
		line = out.Transcript
	}
	if c.model.key != "" {
		start := time.Now()
		b := book{Title: "我走过的路", Notes: rehearsalNotes}
		out.Reply, _, err = c.model.interview(ctx, b, "", line, nil)
		if err != nil {
			out.Error = "没有收到采访者的回复，请检查文字模型的地址、协议和权限。"
			send(w, 502, out)
			return
		}
		out.ReplyMS = time.Since(start).Milliseconds()
		if c.voice.key != "" {
			var pcm []byte
			start = time.Now()
			err = c.voice.speak(ctx, out.Reply, func(chunk []byte) error {
				if len(pcm) == 0 {
					out.FirstAudioMS = time.Since(start).Milliseconds()
				}
				pcm = append(pcm, chunk...)
				return nil
			})
			if err != nil {
				out.Error = "收到了文字回复，语音没有合成成功。请检查合成模型和音色。"
				send(w, 502, out)
				return
			}
			out.Audio = speechWAV(pcm)
		}
	}
	send(w, 200, out)
}
