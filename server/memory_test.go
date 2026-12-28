package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 用协议替身控制语义判断，时间、重复、更正、成稿范围走真实数据库和接口。
func TestRepeatedDatesAndCorrection(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	input := make(chan string, 12)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, _ := io.ReadAll(r.Body)
		input <- string(in)
		io.WriteString(w, `{"choices":[{"message":{"content":"【忆】嗯，您接着讲。"}}]}`)
	}))
	defer upstream.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL, key: "example", name: "example"}
	say := func(line string) (int64, string) {
		t.Helper()
		var res struct {
			ID     int64
			Notice string
		}
		if err := json.Unmarshal(request(t, h, code, "POST", path+"/entries", map[string]string{"body": line}, 201), &res); err != nil || res.Notice != "" {
			t.Fatalf("%+v %v", res, err)
		}
		var q string
		if err := s.db.QueryRow(t.Context(), `SELECT body FROM entries WHERE book_id=$1 AND kind='question' ORDER BY id DESC LIMIT 1`, bid).Scan(&q); err != nil {
			t.Fatal(err)
		}
		return res.ID, q
	}
	if _, reply := say("我是1956年出生的。"); strings.Contains(reply, "【") {
		t.Fatal(reply)
	}
	id, reply := say("我1948年就上小学了。")
	if strings.ContainsAny(reply, "?？") || strings.Contains(reply, "1948") {
		t.Fatal(reply)
	}
	request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, id), map[string]bool{"selected": true}, 204)
	request(t, h, code, "POST", path+"/suggest/draft", nil, 400)
	request(t, h, code, "PUT", fmt.Sprintf("%s/memories/%d", path, id), map[string]string{"action": "confirm"}, 400)
	_, reply = say("没错，一九四八年我念的小学。")
	if strings.Count(reply, "？") != 1 || !strings.Contains(reply, "哪一年") {
		t.Fatal(reply)
	}
	fixed, _ := say("是1962年，我记岔了。")
	var view struct{ Entries []entry }
	if err := json.Unmarshal(request(t, h, code, "GET", path, nil, 200), &view); err != nil {
		t.Fatal(err)
	}
	for _, e := range view.Entries {
		if e.ID == id && (e.Eligible || e.Selected) {
			t.Fatal("已被更正的原话仍可以在手机上入稿")
		}
	}
	timeline, err := s.timeline(t.Context(), bid)
	if err != nil || len(timeline) != 2 || timeline[1].ID != fixed || timeline[1].State != "confirmed" || timeline[1].Year != 1962 ||
		!strings.Contains(timeline[1].Text, "上小学") {
		t.Fatalf("更正未替代原话 %+v %v", timeline, err)
	}
	var original string
	if err = s.db.QueryRow(t.Context(), "SELECT body FROM entries WHERE id=$1", id).Scan(&original); err != nil || !strings.Contains(original, "1948") {
		t.Fatal(original, err)
	}
	// 出生年份和已说清的入学年份各整理一次，错误年份和重复说法不发送。
	if len(input) != 2 {
		t.Fatalf("应只整理出生和更正两条消息，调用了%d次", len(input))
	}
	for range 2 {
		in := <-input
		if strings.Contains(in, "1948") || strings.Contains(in, "一九四八") {
			t.Fatalf("错误的年份不应送给模型 %s", in)
		}
	}
	say("后来我常去学校后面的小河摸鱼。")
	request(t, h, code, "POST", path+"/suggest/memoir", nil, 200)
	for range 2 {
		in := <-input
		if strings.Contains(in, "1948") || strings.Contains(in, "一九四八") || !strings.Contains(in, "1962年") || !strings.Contains(in, "上小学") {
			t.Fatal(in)
		}
	}
}

func TestUnusualMemoryAndRecall(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	logs := make(chan string, 10)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, _ := io.ReadAll(r.Body)
		logs <- string(in)
		label := "聊"
		if strings.Contains(string(in), "对方现在说：我小时候天天划船上学") {
			label = "疑"
		} else if strings.Contains(string(in), "对方现在说：爸爸撑船") || strings.Contains(string(in), "对方现在说：今天想吃碗面") {
			label = "忆"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"【%s】嗯，慢慢说。"}}]}`, label)
	}))
	defer upstream.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL, key: "example", name: "example"}
	say := func(line string) {
		request(t, h, code, "POST", path+"/entries", map[string]string{"body": line}, 201)
	}
	// 小模型实测会把提到菜价的普通闲聊也标为往事。
	say("今天想吃碗面。")
	say("我小时候天天划船上学。")
	say("我小时候天天划船上学。")
	rows, err := s.timeline(t.Context(), bid)
	if err != nil || len(rows) != 1 || rows[0].State != "pending" {
		t.Fatalf("重复不能当作证据 %+v %v", rows, err)
	}
	say("对，没错！")
	say("爸爸撑船，我给他打下手。")
	rows, err = s.timeline(t.Context(), bid)
	if err != nil || len(rows) != 2 || rows[0].State != "confirmed" || rows[1].Text != "爸爸撑船，我给他打下手。" {
		t.Fatalf("少见的往事没有在澄清后保留 %+v %v", rows, err)
	}
	for range 18 {
		if _, err := s.add(t.Context(), bid, "text", "下午好。", nil); err != nil {
			t.Fatal(err)
		}
	}
	for len(logs) > 0 {
		<-logs
	}
	say("还记得我说过划船的事吗？")
	if in := <-logs; !strings.Contains(in, "我小时候天天划船上学。") {
		t.Fatalf("没有找回旧事 %s", in)
	}
}

func TestMemoryControlsAndPrivateLines(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	other, otherbid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	add := func(text string) int64 {
		id, err := s.add(t.Context(), bid, "text", text, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("今天吃了碗面。")
	add("我希望明年去武汉上大学。")
	add("我小时候去过月亮上，开玩笑的。")
	add("后来去过香港，这事别写。")
	add("那年还去了澳门。")
	add("这件事不要写进书里。")
	add("那年我去了台北。")
	add("这段先别写。")
	add("后来到过厦门。")
	add("不写这段。")
	add("那年我和哥哥吵了一架。")
	add("别写进书里。")
	add("我小时候偷偷去过水库。")
	add("别记下来。")
	add("当年我在城里欠了一笔钱。")
	add("我刚才说错了，这段别写。")
	early := add("我1948年就参加工作了。")
	born := add("我是1956年出生的。")
	story := add("1977年我去了广东。还有一句悄悄话。")
	item := fmt.Sprintf("%s/entries/%d", path, story)
	request(t, h, code, "PATCH", item, map[string]any{"selected": true, "excerpt": "1977年我去了广东。"}, 204)
	proposal := func() string {
		var res struct{ Text string }
		if err := json.Unmarshal(request(t, h, code, "POST", path+"/suggest/memoir", nil, 200), &res); err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	if got := proposal(); got != "我是1956年出生的。\n\n1977年我去了广东。" {
		t.Fatal(got)
	}
	items, err := s.timeline(t.Context(), bid)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range items {
		if m.ID == story && m.Text != "1977年我去了广东。" {
			t.Fatalf("更改往事时混入了摘录外的部分 %s", m.Text)
		}
	}
	request(t, h, other, "PUT", fmt.Sprintf("/api/books/%d/memories/%d", otherbid, born), map[string]string{"action": "exclude"}, 404)
	request(t, h, code, "PUT", fmt.Sprintf("%s/entries/%d/transcript", path, early), map[string]string{"text": "我1974年参加工作了。"}, 200)
	request(t, h, code, "PATCH", item, map[string]bool{"selected": false}, 204)
	request(t, h, code, "PUT", item+"/transcript", map[string]string{"text": "1977年我去了广西。还有一句悄悄话。"}, 200)
	if got := proposal(); got != "我是1956年出生的。\n\n我1974年参加工作了。" {
		t.Fatal(got)
	}
	earlyPath := fmt.Sprintf("%s/memories/%d", path, early)
	request(t, h, code, "PUT", earlyPath, map[string]string{"action": "correct", "text": "1975年我参加工作。"}, 204)
	if got := proposal(); !strings.Contains(got, "1975") || strings.Contains(got, "1974") {
		t.Fatal(got)
	}
	request(t, h, code, "PUT", earlyPath, map[string]string{"action": "exclude"}, 204)
	if got := proposal(); got != "我是1956年出生的。" {
		t.Fatal(got)
	}
}

func TestRestatedExperience(t *testing.T) {
	s := database(t)
	h := s.routes()
	for _, tc := range []struct{ old, correction, want string }{
		{"我1972年在沈阳工作。", "我说错了，我1973年在大连工作。", "我1973年在大连工作。"},
		{"我1972年在沈阳工作。", "不是1972年，是1973年在大连工作。", "1973年在大连工作。"},
		{"那年我在沈阳工作。", "我说错了，是在大连工作。", "在大连工作。"},
		{"我1972年在沈阳工作。", "我说错了，是1973年。", "我1973年在沈阳工作。"},
		{"我 1972 年在沈阳工作。", "是 1973 年，我记岔了。", "我 1973 年在沈阳工作。"},
		{"我1972年在沈阳工作。", "我记错了，年份想不起来了。", ""},
		{"我1972年在沈阳工作。", "我说错了，是大连。", ""},
		{"我1972年在沈阳工作。", "我说错了，我1973年二月三十日在大连工作。", ""},
	} {
		t.Run(tc.correction, func(t *testing.T) {
			code, bid := trial(t, s)
			path := fmt.Sprintf("/api/books/%d", bid)
			old, err := s.add(t.Context(), bid, "voice", tc.old, nil)
			if err != nil {
				t.Fatal(err)
			}
			request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, old), map[string]bool{"selected": true}, 204)
			id, err := s.add(t.Context(), bid, "voice", tc.correction, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				request(t, h, code, "POST", path+"/suggest/memoir", nil, 400)
				return
			}
			// 摘录应预填更正后的往事，聊天气泡仍然显示本人当时说的话。
			var view struct{ Entries []entry }
			if err = json.Unmarshal(request(t, h, code, "GET", path, nil, 200), &view); err != nil {
				t.Fatal(err)
			}
			last := view.Entries[len(view.Entries)-1]
			if last.Body != tc.correction || last.Excerpt != tc.want {
				t.Errorf("聊天原话或摘录有误，得到 %+v", last)
			}
			request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, id), map[string]bool{"selected": true}, 204)
			var got struct{ Text string }
			data := request(t, h, code, "POST", path+"/suggest/memoir", nil, 200)
			if err = json.Unmarshal(data, &got); err != nil || got.Text != tc.want {
				t.Fatalf("改口之后应只采用 %q，实际得到 %q，%v", tc.want, got.Text, err)
			}
		})
	}
}

func TestSpokenCorrectionAndExplanation(t *testing.T) {
	s := database(t)
	_, bid := trial(t, s)
	ctx := t.Context()
	add := func(line string) int64 {
		id, err := s.add(ctx, bid, "voice", line, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("那年我在沈阳工作。")
	add("我说错了，不是沈阳，是大连。")
	source := add("我三岁那年就当了大学校长。")
	if _, err := s.db.Exec(ctx, `UPDATE memories SET state='pending',concern='需要再听本人说清楚' WHERE source=$1`, source); err != nil {
		t.Fatal(err)
	}
	repeat := add("我没记错。")
	q, err := s.ask(ctx, book{ID: bid}, repeat, nil, s.model)
	if err != nil || q.clarifies != source || !strings.Contains(q.text, "校长") {
		t.Fatal(q, err)
	}
	if err = s.keepReply(ctx, bid, q); err != nil {
		t.Fatal(err)
	}
	add("是的，是学校排节目，我演校长。")
	rows, err := s.timeline(ctx, bid)
	if err != nil || len(rows) != 2 || rows[0].Text != "那年我在大连工作。" ||
		!strings.Contains(rows[1].Text, "我演校长") || strings.Contains(rows[1].Text, "当了大学校长") {
		t.Fatal(rows, err)
	}
}

func TestRetractBeforeCorrection(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	ctx := t.Context()
	path := fmt.Sprintf("/api/books/%d", bid)
	add := func(text string) int64 {
		id, err := s.add(ctx, bid, "voice", text, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	year := add("我1972年参加工作。")
	request(t, s.routes(), code, "PATCH", fmt.Sprintf("%s/entries/%d", path, year), map[string]bool{"selected": true}, 204)
	add("我一九七二年参加工作。")
	retraction := add("不对，我刚才记岔了。")
	request(t, s.routes(), code, "POST", path+"/suggest/memoir", nil, 400)
	q, err := s.ask(ctx, book{ID: bid}, retraction, nil, s.model)
	if err != nil || q.clarifies != year || !strings.Contains(q.text, "先不写") {
		t.Fatal(q, err)
	}
	if err = s.keepReply(ctx, bid, q); err != nil {
		t.Fatal(err)
	}
	add("是1973年。")
	add("后来搬去天津了。")
	add("刚才我说错了。")
	id := add("我想不起来了。")
	reply, err := s.ask(ctx, book{ID: bid}, id, nil, s.model)
	if err != nil || strings.Contains(reply.text, "？") {
		t.Fatal(reply, err)
	}
	result := request(t, s.routes(), code, "POST", path+"/suggest/memoir", nil, 200)
	if !strings.Contains(string(result), "我1973年参加工作。") || strings.Contains(string(result), "天津") {
		t.Fatal(string(result))
	}
}

func TestTwoBirthYears(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	ctx := t.Context()
	add := func(text string) int64 {
		id, err := s.add(ctx, bid, "text", text, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("我是1956年出生的。")
	add("我1958年出生。")
	request(t, s.routes(), code, "POST", fmt.Sprintf("/api/books/%d/suggest/memoir", bid), nil, 400)
	m, err := s.timeline(ctx, bid)
	if err != nil || len(m) != 2 || m[0].State != "pending" || m[1].State != "pending" {
		t.Fatal(m, err)
	}
	again := add("我出生在一九五八年。")
	q, err := s.ask(ctx, book{ID: bid}, again, nil, s.model)
	if err != nil || q.clarifies != m[1].ID {
		t.Fatal(q, err)
	}
	if err = s.keepReply(ctx, bid, q); err != nil {
		t.Fatal(err)
	}
	add("一九五八年。")
	m, err = s.timeline(ctx, bid)
	if err != nil || len(m) != 1 || m[0].State != "confirmed" || m[0].Birth != 1958 {
		t.Fatal(m, err)
	}
}

func TestSpokenNumbers(t *testing.T) {
	for _, tc := range []struct{ old, reply, corrected string }{
		{"我一九四八年就开始念小学。", "是1962。", "我1962年就开始念小学。"},
		{"我一九四八年就开始念小学。", "不是1948年，是1962年。", "我1962年就开始念小学。"},
		{"我 1948 年就开始念小学。", "不是一九四八年，是 1962 年。", "我 1962 年就开始念小学。"},
		{"我在 1983 年 2 月 29 日参加工作。", "是 2 月 28 日。", "我在 1983 年 2 月 28 日参加工作。"},
		{"我1956年出生，1974年去武汉。", "不是一九七四，是一九七五。", "我1956年出生，一九七五年去武汉。"},
		{"我十八岁第一次出远门。", "不是八岁，是九岁。", ""},
		{"那年是妈妈带我进的城。", "不是妈妈，是我爸。", "那年是我爸带我进的城。"},
		{"我1974年去武汉，后来才想起一九七四年我还去过无锡。", "不是1974年，是1975年。", ""},
		{"阿三年我去念大学。", "八三年。", "八三年我去念大学。"},
		{"我当时一百五十岁。", "十五岁。", "我当时十五岁。"},
		{"我在1983年二月二十九日参加工作。", "是二月二十八号。", "我在1983年二月二十八号参加工作。"},
		{"我1956年出生，1974年去武汉。", "说错了，1975年。", ""},
		{"我和姐姐从南京到了南京的亲戚家。", "不是南京，是南宁。", ""},
	} {
		if got, _ := amendedClaim(tc.old, tc.reply); got != tc.corrected {
			t.Errorf("对 %q 补充 %q 后得到 %q", tc.old, tc.reply, got)
		}
	}
}

func TestAmbiguousCorrection(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	ctx := t.Context()
	original, err := s.add(ctx, bid, "voice", "我1974年去武汉，一九七四年还去过无锡。", nil)
	if err != nil {
		t.Fatal(err)
	}
	change, err := s.add(ctx, bid, "text", "不是1974年，是1975年。", nil)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.ask(ctx, book{ID: bid}, change, nil, s.model)
	if err != nil || q.clarifies != original || !strings.Contains(q.text, "单独讲") {
		t.Fatal(q, err)
	}
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	request(t, h, code, "POST", path+"/suggest/memoir", nil, 400)
	if err = s.keepReply(ctx, bid, q); err != nil {
		t.Fatal(err)
	}
	fixed := "我1975年去无锡。"
	if _, err = s.add(ctx, bid, "voice", fixed, nil); err != nil {
		t.Fatal(err)
	}
	result := request(t, h, code, "POST", path+"/suggest/memoir", nil, 200)
	if !strings.Contains(string(result), fixed) || strings.Contains(string(result), "不是") || strings.Contains(string(result), "武汉") {
		t.Fatal(string(result))
	}
}

func TestDraftYearsFollowEvents(t *testing.T) {
	const story = "我一九五六年出生。1962 年我念小学。我 1974 年进厂。我在 1980 年结婚。"
	for _, draft := range []string{
		"我 1962 年出生。",
		"我一九五六年上小学。",
		"1980年我进厂。1974年我结婚。",
	} {
		if groundedDraft(story, draft) {
			t.Errorf("把材料里已有的年份配给了另一件事：%s", draft)
		}
	}
	if !groundedDraft(story, "1980年我结婚了。说起上学，我一九六二年上的小学。") {
		t.Error("倒叙不应改变年份判断")
	}
	if !groundedDraft("我1974年在上海工作。我1985年在大连工作。", "一九八五年我在大连工作。") {
		t.Error("不同时期的同类经历都应保留")
	}
	if groundedDraft("1985年我爸退休。我2001年退休。", "我1985年退休。") {
		t.Error("不能把父亲退休的年份用到本人身上")
	}
}

func TestDraftWithInventedDetails(t *testing.T) {
	const source = "一九八四年九月，我爸送我去武汉上学。他说“你睡吧，到站我叫你”。"
	if !groundedDraft(source, "1984 年 9 月，爸说：“你睡吧！到站我叫你。”") {
		t.Error("不应因换了标点或数字写法拒绝原话")
	}
	for _, text := range []string{"我一九八五年去了武汉。", "那年我十八岁。", "他说“别怕，爸在呢”。"} {
		if groundedDraft(source, text) {
			t.Error("放过了没有依据的说法", text)
		}
	}
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	if _, err := s.add(t.Context(), bid, "text", source, nil); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"一九八五年，我父亲说“别怕，爸在呢”。"}}]}`)
	}))
	defer upstream.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: upstream.URL, key: "example", name: "example"}
	h := s.routes()
	var res struct{ Text, Notice string }
	if err := json.Unmarshal(request(t, h, code, "POST", path+"/suggest/memoir", nil, 200), &res); err != nil || res.Notice == "" || res.Text != source {
		t.Fatal(res, err)
	}
	request(t, h, code, "PATCH", path, map[string]string{"draft": "我爸送我去的武汉。"}, 200)
	request(t, h, code, "POST", path+"/suggest/memoir-revision", nil, 422)
}
