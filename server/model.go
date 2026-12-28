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

// 两种接口共用同一份访谈上下文，只在请求和回包处适配协议。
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
		image := "data:" + http.DetectContentType(photo) + ";base64," + base64.StdEncoding.EncodeToString(photo)
		switch m.protocol {
		case "openai_chat":
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": image}})
		case "openai_responses":
			parts = append(parts, map[string]string{"type": "input_image", "image_url": image})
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
	req.Header.Set("Authorization", "Bearer "+m.key)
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
		Status string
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
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		return "", errors.New("没有收到完整模型回复")
	}
	return out, nil
}
