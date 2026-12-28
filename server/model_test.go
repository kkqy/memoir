package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelFormats(t *testing.T) {
	for _, tc := range []struct {
		protocol, endpoint, field, value, photo, response, partial string
	}{
		{"openai_chat", "/chat/completions", "Authorization", "Bearer sample", "image_url",
			`{"choices":[{"message":{"content":"那时住在哪儿？"},"finish_reason":"stop"}]}`,
			`{"choices":[{"message":{"content":"没说完"},"finish_reason":"length"}]}`},
		{"openai_responses", "/responses", "Authorization", "Bearer sample", "input_image",
			`{"status":"completed","output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"那时住在哪儿？"}]}]}`,
			`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"没说完"}]}]}`},
		{"anthropic_messages", "/messages", "x-api-key", "sample", "image",
			`{"content":[{"type":"thinking","text":"内部思考"},{"type":"text","text":"那时住在哪儿？"}],"stop_reason":"end_turn"}`,
			`{"content":[{"type":"text","text":"没说完"}],"stop_reason":"max_tokens"}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1"+tc.endpoint || r.Header.Get(tc.field) != tc.value {
					t.Error("请求路径或认证有误")
				}
				if tc.protocol == "anthropic_messages" && r.Header.Get("anthropic-version") != "2023-06-01" {
					t.Error("缺少版本")
				}
				data, _ := io.ReadAll(r.Body)
				body := string(data)
				if !json.Valid(data) || !strings.Contains(body, "采访提纲") {
					t.Errorf("缺少提纲 %s", body)
				}
				if strings.Contains(body, "未完") {
					io.WriteString(w, tc.partial)
					return
				}
				switch {
				case strings.Contains(body, "提高思考等级"):
					want := map[string]string{
						"openai_chat":        `"reasoning_effort":"high"`,
						"openai_responses":   `"reasoning":{"effort":"high"}`,
						"anthropic_messages": `"output_config":{"effort":"high"}`,
					}
					if !strings.Contains(body, want[tc.protocol]) ||
						(tc.protocol == "anthropic_messages" && !strings.Contains(body, `"thinking":{"type":"adaptive"}`)) {
						t.Errorf("请求没有应用所选思考等级 %s", body)
					}
				case strings.Contains(body, "关闭思考"):
					want := map[string]string{
						"openai_chat":        `"reasoning_effort":"none"`,
						"openai_responses":   `"reasoning":{"effort":"none"}`,
						"anthropic_messages": `"thinking":{"type":"disabled"}`,
					}
					if !strings.Contains(body, want[tc.protocol]) || strings.Contains(body, "output_config") {
						t.Errorf("关闭思考时格式错误 %s", body)
					}
				case strings.Contains(body, "reasoning") || strings.Contains(body, "thinking") || strings.Contains(body, "output_config"):
					t.Error("默认设置向模型发送了额外的思考参数")
				}
				if !strings.Contains(body, `"type":"`+tc.photo+`"`) || !strings.Contains(body, "image/png") || !strings.Contains(body, "iVBORw0KGgo=") {
					t.Errorf("图片格式不符合协议 %s", body)
				}
				if tc.protocol == "openai_responses" && !strings.Contains(body, `"store":false`) {
					t.Error("未关闭 Responses 存储")
				}
				io.WriteString(w, tc.response)
			}))
			defer upstream.Close()
			m := textModel{protocol: tc.protocol, baseURL: upstream.URL + "/v1/", name: "demo", key: "sample"}
			answer, err := m.generate(t.Context(), "采访提纲", "这张照片", []byte("\x89PNG\r\n\x1a\n"))
			if err != nil || answer != "那时住在哪儿？" {
				t.Fatalf("提问 %q，错误 %v", answer, err)
			}
			if _, err = m.generate(t.Context(), "采访提纲", "未完", nil); err == nil {
				t.Error("接受了被截断的回复")
			}
			for effort, prompt := range map[string]string{"high": "提高思考等级", "none": "关闭思考"} {
				m.effort = effort
				if answer, err := m.generate(t.Context(), "采访提纲", prompt, []byte("\x89PNG\r\n\x1a\n")); err != nil || answer != "那时住在哪儿？" {
					t.Fatalf("含思考过程的回复解析错误 %q %v", answer, err)
				}
			}
		})
	}
}
