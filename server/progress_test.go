package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAdminProgress(t *testing.T) {
	s := database(t)
	ctx := t.Context()
	_, err := s.db.Exec(ctx, `
		INSERT INTO narrators(alias,access_hash,active) VALUES
			('李爷爷','a',true),('陈老师','b',false),('刚邀请','c',true);
		INSERT INTO books(narrator_id,title,draft) VALUES
			(1,'私密书名',E'私密\n 正文'),(1,'第二本',E' \n　'),(2,'第三本','手写稿');
		INSERT INTO entries(book_id,kind,body,photo,selected,created_at) VALUES
			(1,'text','私密聊天',NULL,true,now()-interval '10 days'),
			(1,'voice','私密转写',NULL,true,now()-interval '2 days'),
			(1,'photo','私密图注','photo',true,now()-interval '1 day'),
			(1,'question','私密回复',NULL,false,now()),
			(2,'voice','私密转写',NULL,false,now()-interval '11 days'),
			(2,'text','重复',NULL,false,now()-interval '9 days'),
			(2,'text','已更正',NULL,false,now()-interval '9 days'),
			(2,'text','不入书',NULL,false,now()-interval '9 days'),
			(3,'text','私密聊天',NULL,false,now());
		INSERT INTO memories(source,book_id,body,state) VALUES
			(1,1,'私密往事','recorded'),(2,1,'私密往事','pending'),
			(5,2,'私密往事','confirmed'),(6,2,'重复','repeat'),
			(7,2,'已更正','replaced'),(8,2,'不入书','excluded')`)
	if err != nil {
		t.Fatal(err)
	}
	var d adminProgress
	if err := s.loadProgress(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.People) != 3 || d.Active != 2 || d.Books != 3 || d.Total.Messages() != 9 ||
		d.Total.Materials() != 8 || d.Total.Drafts != 2 || d.Total.Characters != 7 {
		t.Fatalf("多书或已暂停的讲述者统计错误 %v", d)
	}
	if n := d.People[0]; n.Alias != "刚邀请" || len(n.Books) != 0 || n.Total != (progressCounts{}) {
		t.Fatalf("还没有创建书的讲述者不应计入书或素材 %v", n)
	}
	n := d.People[2]
	p := n.Total
	var lastPhoto time.Time
	if err := s.db.QueryRow(ctx, "SELECT created_at FROM entries WHERE kind='photo'").Scan(&lastPhoto); err != nil {
		t.Fatal(err)
	}
	if len(n.Books) != 2 || p.Texts != 4 || p.Voices != 2 || p.Photos != 1 || p.Replies != 1 ||
		p.Recent != 2 || p.Selected != 2 || p.Stories != 2 || p.Confirmed != 1 || p.Pending != 1 ||
		p.Drafts != 1 || p.Characters != 4 || p.Last == nil || !p.Last.Equal(lastPhoto) {
		t.Fatalf("本人讲述、已选素材、往事或书稿统计错误 %v", n)
	}
	h := s.routes()
	req := httptest.NewRequestWithContext(ctx, "GET", "/admin/progress", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), "李爷爷") {
		t.Fatal("未登录也能查看进度")
	}
	login := url.Values{"username": {s.username}, "password": {s.password}}
	req.AddCookie(adminForm(t, h, "/admin/login", login, nil).Result().Cookies()[0])
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	html := w.Body.String()
	if w.Code != 200 || !strings.Contains(html, "李爷爷") || !strings.Contains(html, "书稿 4 字") ||
		strings.Contains(html, "私密") || strings.Contains(html, "手写稿") {
		t.Fatal("进度页缺少书稿统计或泄露了书名、对话、往事或书稿")
	}
}
