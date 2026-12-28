package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPromptSettings(t *testing.T) {
	s := database(t)
	if err := s.loadServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := s.routes()
	cookie := adminForm(t, h, "/admin/login", url.Values{"username": {s.username}, "password": {s.password}}, nil).Result().Cookies()[0]
	const path = "/admin/prompts"
	defaults := promptSet{}.effective()
	// 开关决定是否固定这段文字，即使它恰好和当前版本的内置文案一致。
	form := url.Values{
		"mode_follow_up": {"custom"}, "follow_up": {"  问一件小事。\r\n等对方回答。  "},
		"mode_chat": {"custom"}, "chat": {defaults.Chat},
	}
	if w := adminForm(t, h, path, form, nil); w.Code != 303 {
		t.Fatal("未登录可以修改提示词")
	}
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatalf("尚未启用模型时无法调整提示词 %s", w.Body)
	}
	config := url.Values{"llm_model": {"demo"}, "llm_api_key": {"model-key"}, "llm_reasoning_effort": {"medium"}, "dashscope_api_key": {"voice-key"}}
	if w := adminForm(t, h, "/admin/services", config, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	before := s.currentServices()
	if before.model.prompts.FollowUp != "问一件小事。\n等对方回答。" || before.model.prompts.Chat != defaults.Chat {
		t.Fatal("设置模型后没有保留先前自定义的提示词")
	}
	// 升级前打开的旧页面没有开关，不能把当时的默认值变成自定义提示词。
	oldPage := url.Values{"chat": {"旧版默认闲聊。"}, "interview": {"旧版默认语气。"}}
	if w := adminForm(t, h, path, oldPage, cookie); w.Code != 400 || s.currentServices() != before {
		t.Fatal("未指定提示词来源的旧页面覆盖了现有设置")
	}
	form = url.Values{
		"mode_follow_up": {"default"}, "follow_up": {"旧版本里的默认提示词。"},
		"mode_notes": {"custom"}, "notes": {"   "},
	}
	if w := adminForm(t, h, path, form, cookie); w.Code != 400 || s.currentServices() != before {
		t.Fatal("空白的自定义内容导致同一表单的其他项被部分保存")
	}
	form.Set("notes", "保留原有称呼。")
	if w := adminForm(t, h, path, form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	want := before
	want.model.prompts = promptSet{Chat: defaults.Chat, Notes: "保留原有称呼。"}
	if s.currentServices() != want || s.model.prompts.effective().FollowUp != defaults.FollowUp {
		t.Fatal("关闭后没有读取内置提示词，或修改了未提交的场景")
	}
	restart := &server{db: s.db}
	if err := restart.loadServices(t.Context()); err != nil || restart.currentServices() != want {
		t.Fatalf("重启后提示词或服务设置丢失 %v", err)
	}
	if w := adminForm(t, h, path, url.Values{"mode_chat": {"default"}, "mode_notes": {"default"}}, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	var empty bool
	if err := s.db.QueryRow(t.Context(), `SELECT llm_prompts = '{}'::jsonb FROM interview_services WHERE singleton`).Scan(&empty); err != nil || !empty {
		t.Fatalf("全部关闭后数据库仍存有提示词 %v", err)
	}
	if before.model.prompts.FollowUp != "问一件小事。\n等对方回答。" {
		t.Fatal("已接通的通话不应使用后来修改的提示词")
	}
}

// 用户刚回答完时，模型有时会把自然的回应和下一道问题写在一起。
func TestInterviewPace(t *testing.T) {
	const response = "三台机器轮着转，光接线头就够忙的了。"
	const addition = "我刚进厂时看三台织布机，老断线。"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		in := string(body)
		var reply string
		switch {
		case strings.Contains(in, "对方现在说：刚进厂时"):
			if !strings.Contains(in, "阿禾刚刚问过了") {
				t.Error("上轮已经问过，本轮没有提醒模型听完再接话")
			}
			reply = response + "每次断线您是怎么接的呀？\n【纺织厂】" + addition
		case strings.Contains(in, "对方现在说：我小时候常去河边"):
			if strings.Contains(in, "阿禾刚刚问过了") {
				t.Error("把讲述者的提问当成了阿禾的追问")
			}
			reply = "您在河边最爱玩什么？\n【童年】我小时候常去河边。"
		case strings.Contains(in, "对方现在说：我小时候家里有一床红花被"):
			if !strings.Contains(in, "对方想随便聊聊") {
				t.Error("提起往事时忘了对方刚说想闲聊")
			}
			reply = "红花被听着就喜庆。被面是什么样儿的？\n【童年】我小时候家里有一床红花被。"
		case strings.Contains(in, "对方现在说：你倒是问我点儿什么呀"), strings.Contains(in, "对方现在说：你问我吧"):
			if !strings.Contains(in, "对方主动请你问") {
				t.Error("没听出对方现在愿意回答问题")
			}
			if strings.Contains(in, "image_url") && !strings.Contains(in, "自定看图要求") {
				t.Error("请阿禾提问时没有结合照片接话")
			}
			reply = "那床红花被是怎么来的呀？\n【聊】"
		default:
			reply = "您那时候一定很忙，是不是总顾不上吃饭？\n【聊】"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, reply)
	}))
	defer upstream.Close()
	m := textModel{protocol: "openai_chat", baseURL: upstream.URL, name: "demo", key: "sample"}
	turn, err := m.interview(t.Context(), book{}, nil, "阿禾　当时在厂里做什么呢？\n", "刚进厂时看三台织布机，老断线。", nil)
	if err != nil || turn.reply != response || turn.summary != addition {
		t.Fatalf("未能留下自然的接话和新增记忆 %+v %v", turn, err)
	}
	turn, err = m.interview(t.Context(), book{}, nil, "讲述者　你想听什么？\n", "我小时候常去河边。", nil)
	if err != nil || turn.reply != "您在河边最爱玩什么？" {
		t.Fatalf("聊到新话题时丢失了合适的问题 %+v %v", turn, err)
	}
	turn, err = m.interview(t.Context(), book{}, nil, "", "我那年在厂里上班。", nil)
	if err != nil || questionLine.MatchString(turn.reply) || strings.Contains(turn.reply, "吃饭") {
		t.Fatalf("把推测改成了又一道问题 %+v %v", turn, err)
	}
	history := "讲述者　咱们别老问来问去的，随便聊会儿。\n阿禾　好呀。\n"
	const quilt = "我小时候家里有一床红花被。"
	turn, err = m.interview(t.Context(), book{}, nil, history, quilt, nil)
	if err != nil || turn.reply != "红花被听着就喜庆。" || turn.summary != quilt {
		t.Fatalf("闲聊时应当接话并记下往事 %+v %v", turn, err)
	}
	history += "讲述者　" + quilt + "\n阿禾　" + turn.reply + "\n"
	turn, err = m.interview(t.Context(), book{}, nil, history, "你倒是问我点儿什么呀。", nil)
	if err != nil || turn.reply != "那床红花被是怎么来的呀？" {
		t.Fatalf("对方主动请阿禾提问时仍受之前的闲聊要求影响 %+v %v", turn, err)
	}
	m.prompts.Photo = "自定看图要求"
	turn, err = m.interview(t.Context(), book{}, nil, history, "你问我吧。", []byte("照片"))
	if err != nil || turn.reply != "那床红花被是怎么来的呀？" {
		t.Fatalf("发照片请阿禾提问时未能接上话题 %+v %v", turn, err)
	}
}

func TestPromptScenes(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	type modelInput struct {
		Instructions string
		Input        json.RawMessage
	}
	inputs := make(chan modelInput, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req modelInput
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		inputs <- req
		// 实测有小模型把分类放在回复末尾。语音和聊天都不该读出这个标记。
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"当时您怎么做的呀？\n【忆】"}]}]}`)
	}))
	defer upstream.Close()
	s.services = servicesFromForm(url.Values{"llm_protocol": {"openai_responses"}, "llm_model": {"demo"}, "llm_base_url": {upstream.URL}, "llm_api_key": {"test"}})
	h := s.routes()
	cookie := adminForm(t, h, "/admin/login", url.Values{"username": {s.username}, "password": {s.password}}, nil).Result().Cookies()[0]
	form := url.Values{
		"interview": {"自定语气"}, "memory": {"自定记忆"}, "follow_up": {"自定追问"}, "chat": {"自定闲聊"}, "resume": {"自定续聊"},
		"photo": {"自定照片"}, "notes": {"自定笔记"}, "draft": {"自定写稿"}, "revision": {"自定修订"}, "design": {"自定书籍设计"},
	}
	for _, f := range s.model.prompts.fields() {
		form.Set("mode_"+f.Name, "custom")
	}
	if w := adminForm(t, h, "/admin/prompts", form, cookie); w.Code != 204 {
		t.Fatal(w.Body)
	}
	check := func(instruction string, content ...string) {
		t.Helper()
		select {
		case req := <-inputs:
			if req.Instructions != instruction {
				t.Fatalf("场景指令有误 %s", req.Instructions)
			}
			for _, text := range content {
				if !strings.Contains(string(req.Input), text) {
					t.Fatalf("本轮提示词或上下文有误，缺少 %s", text)
				}
			}
		default:
			t.Fatal("没有请求模型")
		}
	}
	for _, sample := range rehearsalSamples {
		w := adminForm(t, h, "/admin/rehearsal", url.Values{"scene": {sample.Scene}}, cookie)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "当时您怎么做的呀？") || strings.Contains(w.Body.String(), "【忆】") {
			t.Fatalf("试访回应异常 %s", w.Body)
		}
		check("自定语气\n\n自定记忆\n\n"+interviewFormat, form.Get(sample.Scene), sample.Line)
	}
	m := s.currentServices().model
	if _, err := m.interview(t.Context(), book{}, nil, "讲述者　今天去买菜了。\n阿禾　买了什么？\n", "青菜和豆腐。", nil); err != nil {
		t.Fatal(err)
	}
	check("自定语气\n\n自定记忆\n\n"+interviewFormat, "自定闲聊", "青菜和豆腐")
	turn, err := m.interview(t.Context(), book{}, nil, "阿禾　这是在哪里？\n", "小时候住的地方", []byte("照片"))
	if err != nil || turn.label != "忆" {
		t.Fatalf("聊照片时没有正确分类 %s %v", turn.label, err)
	}
	check("自定语气\n\n自定记忆\n\n"+interviewFormat, "自定照片", "input_image")

	path := fmt.Sprintf("/api/books/%d", bid)
	id, err := s.add(t.Context(), bid, "text", "小时候在码头住。", nil)
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, id), map[string]bool{"selected": true}, 204)
	request(t, h, code, "PATCH", path, map[string]string{"draft": "我在码头住过。"}, 200)
	for part, instruction := range map[string]string{"notes": "自定笔记", "memoir": "自定写稿", "revision": "自定写稿\n自定修订"} {
		request(t, h, code, "POST", path+"/suggest/"+part, nil, 200)
		if part != "notes" {
			instruction += "\n\n自定书籍设计\n\n" + shortDesignFormat
		}
		check(instruction, "小时候在码头住。")
	}
}
