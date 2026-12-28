package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestIncrementalDocument(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	other, second := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	ctx := t.Context()
	// 让模型看到和手机、语音相同的材料。一次调用要同时得到口语回复和增量。
	type input struct{ System, Text, Image string }
	inputs := make(chan input, 16)
	outputs := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Instructions string
			Input        []struct {
				Content []struct {
					Text  string
					Image string `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		parts := in.Input[0].Content
		req := input{System: in.Instructions, Text: parts[0].Text}
		if len(parts) > 1 {
			req.Image = parts[1].Image
		}
		inputs <- req
		select {
		case out := <-outputs:
			fmt.Fprintf(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}]}`, out)
		default:
			t.Error("一次讲述触发了额外的模型调用")
			w.WriteHeader(500)
		}
	}))
	defer upstream.Close()
	s.model = textModel{key: "test", name: "test", protocol: "openai_responses", baseURL: upstream.URL}
	tell := func(body, out string, photo bool) (int64, input) {
		t.Helper()
		outputs <- out
		post := map[string]any{"body": body}
		if photo {
			post["photo"] = []byte("\x89PNG\r\n\x1a\n")
		}
		var result struct {
			ID     int64
			Notice string
		}
		err := json.Unmarshal(request(t, h, code, "POST", path+"/entries", post, 201), &result)
		if err != nil || result.Notice != "" || len(inputs) != 1 {
			t.Fatalf("聊天和记忆没有一起完成 %+v %v", result, err)
		}
		return result.ID, <-inputs
	}
	read := func() []paragraph {
		t.Helper()
		var view struct {
			Document []paragraph
			Entries  []entry
			Book     book
		}
		err := json.Unmarshal(request(t, h, code, "GET", path, nil, 200), &view)
		if err != nil || view.Book.Draft != "书稿原样保留" || view.Book.Notes != "下回聊聊织布" {
			t.Fatalf("整理记忆改动了本人笔记或书稿 %v", err)
		}
		for _, e := range view.Entries {
			if e.Kind == "question" && strings.Contains(e.Body, "【") {
				t.Fatalf("口语中混入了记忆操作 %s", e.Body)
			}
		}
		return view.Document
	}
	request(t, h, code, "PATCH", path, map[string]string{"notes": "下回聊聊织布", "draft": "书稿原样保留"}, 200)
	request(t, h, other, "GET", path, nil, 404)
	first, initial := tell("我小时候啊，就住在大槐树旁边。", "您那时喜欢玩什么？\n【童年】小时候，我住在大槐树旁。", false)
	work, prior := tell("我十六岁进了厂。", "您在厂里做什么？\n【工厂】十六岁，我进了厂。", false)
	const together = "十六岁，我进了厂。这是我每天看的三台织布机。"
	detail, withPhoto := tell("这是我每天看的三台织布机。", "您是怎么学会的？\n【工厂】我每天看三台织布机。", true)
	prefix, _, _ := strings.Cut(prior.Text, "\n本人保存")
	if initial.System != prior.System || prior.System != withPhoto.System ||
		!strings.HasPrefix(withPhoto.Text, prefix) || !strings.Contains(prefix, "小时候，我住在大槐树旁。") ||
		!strings.Contains(withPhoto.Text, "十六岁，我进了厂。") || !strings.Contains(withPhoto.Image, "image/png") ||
		strings.Contains(withPhoto.Text, "书稿原样保留") {
		t.Fatalf("请求的固定前缀、文档或当轮照片不正确 %+v", withPhoto)
	}
	doc := read()
	if len(doc) != 2 || doc[1].Text != together || !slices.Equal(doc[1].Sources, []int64{work, detail}) || doc[0].ID != first {
		t.Fatalf("未将同一件往事的两个来源合并 %v", doc)
	}
	var stats adminProgress
	if err := s.loadProgress(ctx, &stats); err != nil || stats.Total.Stories != 3 || stats.Total.Paragraphs != 2 || stats.Total.Summarized != 3 {
		t.Fatalf("后台没有区分讲述条数和文档段数 %+v %v", stats.Total, err)
	}
	// 跨过短对话窗口，再用新服务实例读取同一本书。
	for range 7 {
		if _, err := s.add(ctx, bid, "text", "下午好。", nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{{"咱们就随便聊聊。", "好呀。"}, {"今天风挺大。", "风一大，出门都得裹紧点。"}} {
		if _, err := s.add(ctx, bid, "text", pair[0], nil); err != nil {
			t.Fatal(err)
		}
		if err := s.keepReply(ctx, bid, chatReply{text: pair[1]}); err != nil {
			t.Fatal(err)
		}
	}
	h = (&server{db: s.db, services: s.services}).routes()
	_, later := tell("我的第一份差事是什么？", "您告诉我，您当时看三台织布机。\n【工厂】我每天看三台织布机。", false)
	if !strings.Contains(later.Text, "【工厂】十六岁，我进了厂。\n【工厂】这是我每天看的三台织布机。") || strings.Contains(later.Text, "我十六岁进了厂。") ||
		later.Image != "" || strings.Contains(later.Text, "下午好。") || len(read()) != 2 {
		t.Fatalf("断开后没读到已整理的跨话题记忆，或重复发送了原话和照片 %s", later.Text)
	}
	if !strings.Contains(later.Text, "咱们就随便聊聊。") || !strings.Contains(later.Text, "今天风挺大。") {
		t.Fatal("没有带上前两轮的聊天意愿和正在聊的话题")
	}
	_, _ = tell("", "可以讲讲照片里的人吗？\n【姐姐】这是我的亲姐姐。", true)
	if len(read()) != 2 {
		t.Fatal("只凭照片推断了亲属关系")
	}
	// 即使阿禾刚刚复述过这句话，移出后也不能通过上一句回复把它带回来。
	tell("我以前管了几台机器？", "您说过，您管三台织布机。\n【聊】", false)
	request(t, h, code, "PUT", fmt.Sprintf("%s/memories/%d", path, detail), map[string]string{"action": "exclude"}, 204)
	doc = read()
	if len(doc) != 2 || doc[1].Text != "十六岁，我进了厂。" {
		t.Fatalf("移出补充后应恢复上一版 %v", doc)
	}
	request(t, h, code, "PUT", fmt.Sprintf("%s/memories/%d", path, first), map[string]string{"action": "correct", "text": "我小时候住在井边。"}, 204)
	_, after := tell("聊聊我小时候吧。", "您还记得什么？\n【聊】", false)
	if strings.Contains(after.Text, "织布机") || strings.Contains(after.Text, "大槐树") || !strings.Contains(after.Text, "井边") {
		t.Fatalf("更正或移出的旧说法仍在参与访谈 %s", after.Text)
	}
	if doc := read(); len(doc) != 2 {
		t.Fatalf("只说想聊小时候，也被当成了往事 %v", doc)
	}
	tell("还记得我小时候住哪儿吗", "您说过住在井边。\n【童年】我小时候住在井边。", false)
	if doc := read(); len(doc) != 2 {
		t.Fatalf("漏了问号的追问被重复写进了记忆 %v", doc)
	}
	// 本机试访时，模型把进厂的年龄当成了第一次领工资的年龄。
	const pay = "第一回发工资才十八块钱，我给母亲买了双鞋。"
	tell(pay, "那双鞋是什么样的呀？\n【工厂】我十六岁进厂发工资时，用十八块钱给母亲买了双鞋。", false)
	if doc := read(); len(doc) != 3 || doc[2].Text != pay {
		t.Fatalf("把另一段往事的年龄带到了工资记录里 %v", doc)
	}
	code, path = other, fmt.Sprintf("/api/books/%d", second)
	_, isolated := tell("您好。", "您好！\n【聊】", false)
	if strings.Contains(isolated.Text, "井边") || strings.Contains(isolated.Text, "进了厂") {
		t.Fatal("把别人的记忆发给了模型")
	}
}

func TestDocumentLengthAndSources(t *testing.T) {
	var rows []memory
	for i := range 200 {
		text := strings.Repeat("布", 110)
		if i == 93 {
			text = "到汉口码头的那次。"
		}
		rows = append(rows, memory{Source: int64(i + 1), Text: text, State: "recorded"})
	}
	all := memoryDocument(rows, 0)
	doc := interviewDocument(all, "还记得码头吗？")
	var block strings.Builder
	writeDocument(&block, doc)
	if !strings.Contains(block.String(), "汉口码头") || utf8.RuneCountInString(block.String()) > documentBudget ||
		doc[0].Source != 1 || doc[len(doc)-1].Source != 200 || len(all) != 200 {
		t.Fatalf("长文档没有同时保留开头、有关旧事与最新一段 %d", len(doc))
	}
	rows = []memory{
		{Source: 1, Text: "说错了", State: "pending"},
		{Source: 2, Text: "补充", State: "recorded", Summary: "混有待核对内容", TopicSource: 1},
		{Source: 3, Text: "后来", State: "confirmed", Summary: "又混入待核对内容", TopicSource: 1},
	}
	if doc := memoryDocument(rows, 0); len(doc) != 2 || doc[0].Text != "补充" || doc[1].Text != "后来" {
		t.Fatalf("后来发现有疑点的原话仍在文档里 %+v", doc)
	}
}
