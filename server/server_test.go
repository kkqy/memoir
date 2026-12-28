package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// 每次用独立的 schema 执行真实 SQL，结束后只清理本轮创建的对象。
func database(t *testing.T) *server {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("设置 TEST_DATABASE_URL 可运行 PostgreSQL 集成测试")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	root, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	name := "trial_" + strings.ToLower(rand.Text())
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(ctx, schema); err != nil {
		t.Fatal(err)
	}
	return &server{db: pool, config: config{username: "editor", password: "test-only"}}
}

func trial(t *testing.T, s *server) (string, int64) {
	t.Helper()
	code := rand.Text()
	digest := sha256.Sum256([]byte(code))
	var id int64
	err := s.db.QueryRow(t.Context(), `WITH a AS (
		INSERT INTO narrators(alias,access_hash) VALUES('张老师',$1) RETURNING id)
		INSERT INTO books(title,narrator_id) SELECT '往事 & 照片',id FROM a RETURNING id`, digest[:]).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return code, id
}

func request(t *testing.T, h http.Handler, code, method, path string, data any, status int) []byte {
	t.Helper()
	payload, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(payload))
	r.Header.Set("Authorization", "Bearer "+code)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s 返回 %d，预期 %d，%s", method, path, w.Code, status, w.Body)
	}
	return w.Body.Bytes()
}

func adminForm(t *testing.T, h http.Handler, path string, data url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", path, strings.NewReader(data.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAdminAndSeparation(t *testing.T) {
	s := database(t)
	h := s.routes()
	login := url.Values{"username": {"editor"}, "password": {"wrong"}}
	if adminForm(t, h, "/admin/login", login, nil).Code != 401 {
		t.Fatal("错误密码通过认证")
	}
	login.Set("password", s.password)
	w := adminForm(t, h, "/admin/login", login, nil)
	cookies := w.Result().Cookies()
	if w.Code != 303 || len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatal("管理员会话未建立")
	}
	cookie := cookies[0]
	alias := url.Values{"alias": {"王阿姨"}}
	if adminForm(t, h, "/admin/narrators", alias, nil).Code != 303 {
		t.Fatal("未登录也能创建试访码")
	}
	w = adminForm(t, h, "/admin/narrators", alias, cookie)
	code := regexp.MustCompile(`id="invite" readonly value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if len(code) != 2 {
		t.Fatalf("未返回试访码 %s", w.Body)
	}
	token := code[1]
	var home struct{ Book book }
	if err := json.Unmarshal(request(t, h, token, "GET", "/api/books", nil, 200), &home); err != nil ||
		home.Book.ID == 0 || home.Book.Title != "我的回忆录" {
		t.Fatalf("邀请后没有自动创建唯一一本回忆录 %v %v", home, err)
	}
	tag, err := s.db.Exec(t.Context(), "INSERT INTO books(narrator_id,title) SELECT narrator_id,'重复' FROM books WHERE id=$1 ON CONFLICT DO NOTHING", home.Book.ID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Fatal("数据库允许同一讲述者再建一本回忆录")
	}
	b := home.Book
	other, _ := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", b.ID)
	b.Title = "我的私稿"
	request(t, h, token, "PATCH", path, map[string]string{"title": b.Title, "draft": "第一段正文"}, 200)
	request(t, h, token, "POST", "/api/books", map[string]string{"title": "另外一本"}, 405)
	raw := string(request(t, h, token, "GET", path, nil, 200))
	if !strings.Contains(raw, b.Title) || !strings.Contains(raw, "第一段正文") {
		t.Fatal("尝试另建回忆录时改动了原稿")
	}
	request(t, h, other, "GET", path, nil, 404)
	request(t, h, other, "PATCH", path, map[string]string{"draft": "覆盖"}, 404)
	request(t, h, other, "GET", path+"/export/epub", nil, 404)
	w = adminForm(t, h, "/admin/narrators", url.Values{}, cookie)
	if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), b.Title) {
		t.Error("后台暴露了凭据或书名")
	}
	for _, step := range []struct {
		action string
		status int
	}{{"disable", 401}, {"enable", 200}} {
		if adminForm(t, h, "/admin/narrators/1/access", url.Values{"access": {step.action}}, cookie).Code != 303 {
			t.Fatal("修改状态失败")
		}
		request(t, h, token, "GET", path, nil, step.status)
	}
	adminForm(t, h, "/admin/logout", nil, cookie)
	if adminForm(t, h, "/admin/narrators", alias, cookie).Code != 303 {
		t.Error("已退出的管理员仍能操作")
	}
}

func TestSourceSelectionAndPublication(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 15, 10))); err != nil {
		t.Fatal(err)
	}
	add := func(text string, pic []byte) int64 {
		kind := "text"
		if pic != nil {
			kind = "photo"
		}
		id, err := s.add(t.Context(), bid, kind, text, pic)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	selectItem := func(id int64, excerpt string, status int) {
		request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, id), map[string]any{
			"selected": true, "excerpt": excerpt,
		}, status)
	}
	selectItem(add("那年我去考试。后半句私事。", nil), "那年我去考试。", 204)
	selectItem(add("原始图注", photo.Bytes()), "老家 <1983> & 爸爸", 204)
	add("未选中的照片", photo.Bytes())
	q, err := s.add(t.Context(), bid, "question", "不入书的提问", nil)
	if err != nil {
		t.Fatal(err)
	}
	selectItem(q, "", 404)
	request(t, h, code, "PATCH", path, map[string]string{"draft": "一宿 & 硬座\n<蓝布包>", "notes": "采访者私有线索"}, 200)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		in := string(body)
		for _, exclude := range []string{"后半句私事", "不入书的提问", "私有线索", "原始图注", "未选中"} {
			if strings.Contains(in, exclude) {
				t.Errorf("写稿材料包含 %s", exclude)
			}
		}
		wantPhotos := 0
		if strings.Contains(in, "原文摘录") {
			wantPhotos = 1
		}
		if !strings.Contains(in, "那年我去考试") || !strings.Contains(in, "老家") || strings.Count(in, "data:image/png;base64,") != wantPhotos {
			t.Error("每次都要带入选好的摘录和图注，只有核对笔记需要看照片原图")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"一份新建议"}}]}`)
	}))
	defer upstream.Close()
	s.model = textModel{key: "demo", name: "demo", protocol: "openai_chat", baseURL: upstream.URL}
	request(t, h, code, "POST", path+"/suggest/notes", nil, 200)
	request(t, h, code, "POST", path+"/suggest/memoir", nil, 200)
	request(t, h, code, "POST", path+"/suggest/draft", nil, 200)
	// 重新选入照片时清空图注，仍应导出图片，不把聊天原文印出来。
	reselected := add("原始图注", photo.Bytes())
	selectItem(reselected, "先前的图注", 204)
	request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, reselected), map[string]bool{"selected": false}, 204)
	selectItem(reselected, "", 204)
	data := request(t, h, code, "GET", path+"/export/epub", nil, 200)
	zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if zipReader.File[0].Name != "mimetype" || zipReader.File[0].Method != zip.Store || len(zipReader.File[0].Extra) != 0 {
		t.Fatal("EPUB 容器头错误")
	}
	photos := 0
	var body string
	for _, f := range zipReader.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Name, ".png") {
			photos++
			continue
		}
		if f.Name == "mimetype" {
			continue
		}
		var root struct{ XMLName xml.Name }
		if err := xml.Unmarshal(content, &root); err != nil {
			t.Fatalf("无效的 %s，%v", f.Name, err)
		}
		if f.Name == "book.xhtml" {
			body = string(content)
		}
	}
	if photos != 2 || !strings.Contains(body, "一宿 &amp; 硬座") || !strings.Contains(body, "&lt;蓝布包&gt;") || !strings.Contains(body, "老家 &lt;1983&gt; &amp; 爸爸") {
		t.Fatal(body)
	}
	for _, exclude := range []string{"后半句私事", "不入书的提问", "私有线索", "原始图注", "先前的图注", "未选中", "新建议", "去考试"} {
		if strings.Contains(body, exclude) {
			t.Errorf("导出包含 %s", exclude)
		}
	}
	if _, err := exec.LookPath("typst"); err == nil {
		data := request(t, h, code, "GET", path+"/export/pdf", nil, 200)
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			t.Error("未生成 PDF")
		}
	}
}

func TestTranscriptMemoryAndRevision(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	other, _ := trial(t, s)
	ctx := t.Context()
	h := s.routes()
	path := fmt.Sprintf("/api/books/%d", bid)
	add := func(kind, body string) int64 {
		t.Helper()
		id, err := s.add(ctx, bid, kind, body, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	const raw = "阿三年去武汉市考试"
	id := add("voice", raw)
	item := fmt.Sprintf("%s/entries/%d", path, id)
	transcript := item + "/transcript"
	const corrected = "八三年去武汉考试。"
	const changed = "我一九八三年去武汉考试。只聊这句。"
	request(t, h, other, "PUT", transcript, map[string]string{"text": corrected}, 404)
	request(t, h, code, "PUT", fmt.Sprintf("%s/entries/%d/transcript", path, add("question", "为什么去武汉？")), map[string]string{"text": corrected}, 404)
	request(t, h, code, "PUT", transcript, map[string]string{"text": "  "}, 400)
	update := func(text string) entry {
		t.Helper()
		var e entry
		if err := json.Unmarshal(request(t, h, code, "PUT", transcript, map[string]string{"text": text}, 200), &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	if e := update(corrected); e.Body != corrected || e.Original != raw || e.Selected || e.Excerpt != corrected {
		t.Fatalf("未选用的语音没有沿用校对结果 %+v", e)
	}
	request(t, h, code, "PATCH", item, map[string]any{"selected": true}, 204)
	if e := update(changed); e.Body != changed || e.Original != raw || !e.Selected || e.Excerpt != corrected {
		t.Fatalf("校对改变了已经选入的摘录 %+v", e)
	}

	inputs := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		inputs <- string(body)
		io.WriteString(w, `{"choices":[{"message":{"content":"供本人预览的建议"}}]}`)
	}))
	defer upstream.Close()
	s.model = textModel{key: "demo", name: "demo", protocol: "openai_chat", baseURL: upstream.URL}
	request(t, h, code, "POST", path+"/entries", map[string]string{"body": "那年还去过哪儿？"}, 201)
	if in := <-inputs; !strings.Contains(in, changed) || strings.Contains(in, raw) {
		t.Fatalf("续聊未采用校对结果 %s", in)
	}
	request(t, h, code, "POST", path+"/suggest/revision", nil, 400)
	const notes = "八三年去武汉考试，八四年九月去武汉报到。"
	const draft = "我俩坐了一宿硬座。"
	request(t, h, code, "PATCH", path, map[string]string{"draft": draft, "notes": notes}, 200)
	const instruction = "保留一宿，补上爸说的原话。"
	for _, part := range []string{"draft", "notes", "revision"} {
		request(t, h, code, "POST", path+"/suggest/"+part, map[string]string{"instruction": instruction}, 200)
		in := <-inputs
		if !strings.Contains(in, corrected) || strings.Contains(in, "只聊这句") || strings.Contains(in, raw) ||
			strings.Contains(in, notes) || strings.Contains(in, draft) != (part == "revision") || strings.Contains(in, instruction) != (part == "revision") {
			t.Fatalf("%s 用错了素材范围 %s", part, in)
		}
	}
	if e := update(raw); e.Original != "" || e.Excerpt != corrected {
		t.Fatalf("恢复最初转写时丢失摘录 %+v", e)
	}
	for range 18 {
		add("text", "后来在苏州工作。")
	}
	// 跨过最近记录窗口，重新经 HTTP 读取已保存笔记。
	request(t, h, code, "POST", path+"/entries", map[string]string{"body": "接着讲去武汉那回。"}, 201)
	if in := <-inputs; !strings.Contains(in, notes) || strings.Contains(in, raw) || strings.Contains(in, draft) ||
		!strings.Contains(in, "接着讲去武汉那回") || strings.Count(in, "后来在苏州工作") != 1 {
		t.Fatalf("提问未区分最近访谈、确认笔记和书稿 %s", in)
	}
	var current struct{ Book book }
	data := request(t, h, code, "GET", path, nil, 200)
	if json.Unmarshal(data, &current) != nil || current.Book.Draft != draft || current.Book.Notes != notes {
		t.Error("预览改变了已确认的笔记或手稿")
	}
}

func TestInterviewCommands(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d/entries", bid)
	h := s.routes()
	calls := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, _ := io.ReadAll(r.Body)
		calls <- string(input)
		io.WriteString(w, `{"choices":[{"message":{"content":"【忆】是那天吗？您还记得什么？"}}]}`)
	}))
	defer upstream.Close()
	s.model = textModel{key: "test", name: "demo", baseURL: upstream.URL, protocol: "openai_chat"}
	for _, tc := range []struct{ line, reply string }{
		{"后来我偷偷哭了，这事别写。", "好，咱们略过这段。"},
		{"那段有点记不清了。", "没关系，咱们先放一放，想起来再说。"},
		{"今天不想讲以前的事。", "好呀，咱们聊点别的。"},
		{"我记不清了咱们换个话题吧", "好呀，咱们换个话题，聊点轻松的。"},
		{"今天先聊到这儿吧！", "好，今天先到这儿。咱们下回再聊。"},
		{"我爸说过“这事别写”，后来把日子记在了纸上。", "您还记得什么？"},
	} {
		request(t, h, code, "POST", path, map[string]string{"body": tc.line}, 201)
		var got string
		err := s.db.QueryRow(t.Context(), `SELECT body FROM entries WHERE book_id=$1 ORDER BY id DESC LIMIT 1`, bid).Scan(&got)
		if err != nil || got != tc.reply {
			t.Fatalf("操作 %q 得到 %q，错误 %v", tc.line, got, err)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("预期只发送最后一条讲述，实际请求 %d 次", len(calls))
	}
	if in := <-calls; strings.Contains(in, "偷偷哭了") || !strings.Contains(in, "纸上") {
		t.Errorf("模型收到不该追问的讲述 %s", in)
	}
}
