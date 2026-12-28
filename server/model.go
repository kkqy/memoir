package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type textModel struct {
	protocol, baseURL, name, key string
	effort                       string
	prompts                      promptSet
}

type effortLevel struct{ Value, Label string }

var effortLevels = []effortLevel{
	{"", "跟随模型默认设置"}, {"none", "关闭"}, {"minimal", "极低"},
	{"low", "低"}, {"medium", "中等"}, {"high", "高"}, {"xhigh", "很高"}, {"max", "最高"},
}

func (m textModel) authorize(req *http.Request) {
	if m.protocol == "anthropic_messages" {
		req.Header.Set("x-api-key", m.key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+m.key)
	}
}

// 三种接口共用同一份访谈上下文，只在请求和回包处适配供应商语法。
func (m textModel) generate(ctx context.Context, system, content string, photos ...[]byte) (string, error) {
	body := map[string]any{"model": m.name}
	var endpoint string
	textType := "text"
	if m.protocol == "openai_responses" {
		textType = "input_text"
	}
	parts := []any{map[string]string{"type": textType, "text": content}}
	for _, photo := range photos {
		if len(photo) == 0 {
			continue
		}
		mime := http.DetectContentType(photo)
		image := base64.StdEncoding.EncodeToString(photo)
		switch m.protocol {
		case "openai_chat":
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + mime + ";base64," + image}})
		case "openai_responses":
			parts = append(parts, map[string]string{"type": "input_image", "image_url": "data:" + mime + ";base64," + image})
		case "anthropic_messages":
			parts = append(parts, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": mime, "data": image}})
		}
	}
	switch m.protocol {
	case "openai_chat":
		endpoint = "/chat/completions"
		body["messages"] = []any{map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": parts}}
		if m.effort != "" {
			body["reasoning_effort"] = m.effort
		}
	case "openai_responses":
		endpoint = "/responses"
		body["instructions"] = system
		body["store"] = false
		body["input"] = []any{map[string]any{"role": "user", "content": parts}}
		if m.effort != "" {
			body["reasoning"] = map[string]string{"effort": m.effort}
		}
	case "anthropic_messages":
		endpoint = "/messages"
		body["system"] = system
		body["max_tokens"] = 4096
		body["messages"] = []any{map[string]any{"role": "user", "content": parts}}
		if m.effort == "none" {
			body["thinking"] = map[string]string{"type": "disabled"}
		} else if m.effort != "" {
			body["thinking"] = map[string]string{"type": "adaptive"}
			body["output_config"] = map[string]string{"effort": m.effort}
			// Messages 的输出上限包含思考过程，给书稿正文留出空间。
			body["max_tokens"] = 16384
		}
	default:
		return "", errors.New("未知模型协议")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	ctx, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(m.rootURL(), "/")+endpoint, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	m.authorize(req)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("模型服务返回 HTTP %d", res.StatusCode)
	}
	type block struct{ Type, Text string }
	var result struct {
		Choices []struct {
			Message struct{ Content string }
			Finish  string `json:"finish_reason"`
		}
		Output []struct {
			Type    string
			Content []block
		}
		Status     string
		Content    []block
		StopReason string `json:"stop_reason"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return "", err
	}
	var text strings.Builder
	switch m.protocol {
	case "openai_chat":
		if len(result.Choices) > 0 && result.Choices[0].Finish != "length" {
			text.WriteString(result.Choices[0].Message.Content)
		}
	case "openai_responses":
		if result.Status != "incomplete" {
			for _, item := range result.Output {
				if item.Type != "message" {
					continue
				}
				for _, part := range item.Content {
					if part.Type == "output_text" {
						text.WriteString(part.Text)
					}
				}
			}
		}
	case "anthropic_messages":
		if result.StopReason != "max_tokens" {
			for _, part := range result.Content {
				if part.Type == "text" {
					text.WriteString(part.Text)
				}
			}
		}
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		return "", errors.New("没有收到完整模型回复")
	}
	return out, nil
}
