package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// 使用管理员正在编辑的地址和密钥。获取列表不修改当前服务，也不需要先选中模型。
func (s *server) listModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := r.ParseForm(); err != nil {
		problem(w, 400, "无法读取设置，请重新获取。")
		return
	}
	m := servicesFromForm(r.PostForm).model
	if err := m.checkEndpoint(); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if err := m.useKey(s.currentServices().model, r.PostForm.Get("clear_llm_key") != ""); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if m.key == "" {
		problem(w, 400, "请先填写文字服务密钥。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	names, err := m.modelNames(ctx)
	if err != nil {
		problem(w, 502, err.Error())
		return
	}
	send(w, 200, map[string][]string{"models": names})
}

func (m textModel) modelNames(ctx context.Context) ([]string, error) {
	endpoint := strings.TrimRight(m.rootURL(), "/") + "/models"
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	var names []string
	var after string
	for {
		address := endpoint
		if after != "" {
			address += "?after_id=" + url.QueryEscape(after)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return nil, errors.New("请检查文字服务地址。")
		}
		m.authorize(req)
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("无法连接文字服务，请检查地址和网络。")
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			switch res.StatusCode {
			case 401, 403:
				return nil, errors.New("无法读取模型列表，请检查密钥和访问权限。")
			case 404, 405:
				return nil, errors.New("服务没有提供模型列表，请检查地址或手动填写模型名称。")
			default:
				return nil, errors.New("获取模型失败，请稍后重试或手动填写模型名称。")
			}
		}
		var page struct {
			Data    []struct{ ID string }
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		err = json.NewDecoder(res.Body).Decode(&page)
		res.Body.Close()
		if err != nil {
			return nil, errors.New("未能识别模型列表，请检查接口协议和地址。")
		}
		for _, item := range page.Data {
			if name := strings.TrimSpace(item.ID); name != "" {
				names = append(names, name)
			}
		}
		if m.protocol != "anthropic_messages" || !page.HasMore || page.LastID == "" || page.LastID == after {
			break
		}
		after = page.LastID
	}
	if len(names) == 0 {
		return nil, errors.New("没有找到可用模型，请检查服务权限或手动填写模型名称。")
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
