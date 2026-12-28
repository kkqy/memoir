package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestBookDesign(t *testing.T) {
	const story = "我爸把蓝布包垫在我头底下。"
	pic := photoRef{12, "去武昌的夜车"}
	// 本机试写时模型曾把题记另起一行，改掉原话，还把图注抄进正文。
	draft, design := readDesign("【装帧】远山\n【题记】\n我爸长叹了一口气。\n【章】一宿硬座\n"+story+
		"\n【配图】照片 1|把蓝布包垫在我头底下\n去武昌的夜车\n【配图】2|火车", "", []string{story}, []photoRef{pic})
	if draft != "第一章　一宿硬座\n\n"+story || design.Style != "远山" || design.After[pic.key()] != textKey(story) {
		t.Fatalf("书稿或配图有误 %q %+v", draft, design)
	}
	// 同一句原话也可以被本人选作图注，正文须保留。
	same, _ := readDesign(story+"\n【配图】1|把蓝布包垫在我头底下\n"+story, "", []string{story}, []photoRef{{12, story}})
	if same != story {
		t.Fatalf("同一句话应在正文中保留一次，得到 %q", same)
	}
	for _, text := range []string{story + "\n" + story, "我在武汉读书。"} {
		_, layout := readDesign(text+"\n【配图】1|蓝布包", "", nil, []photoRef{pic})
		if len(layout.After) != 0 {
			t.Error("原文重复或已被改动，仍然把照片排进了正文")
		}
	}
	pic.caption = "去武昌的夜车上，爹把蓝布包垫在我头底下"
	_, placement := readDesign("娘在家里包好了蓝布包。\n"+story+"\n【配图】1|娘在家里包好了蓝布包", "", nil, []photoRef{pic})
	if placement.After[pic.key()] != textKey(story) {
		t.Error("图注与夜车段落有原话对应，插图却放到了打包行李的段落")
	}
	long := strings.Repeat("河边有几级青石板。", 8) + "他说：“你睡吧。到站我叫你。”" + strings.Repeat("我往窗外看了看。", 16)
	paras := splitProse(long)
	if len(paras) == 1 || strings.Join(paras, "") != long || !strings.Contains(strings.Join(paras, "\n"), "“你睡吧。到站我叫你。”") {
		t.Fatal("分段改变了原文或拆开了引语")
	}
}

func TestShortStory(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	const source = "我爸送我去武汉念大学，我们坐了一宿硬座。"
	if _, err := s.add(t.Context(), bid, "text", source, nil); err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"【装帧】远山\n那年冬天，我爸送我去武汉念大学，我们坐了一宿硬座。"}}]}`)
	}))
	defer model.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: model.URL, name: "demo", key: "demo"}
	var result struct{ Text, Cover string }
	data := request(t, s.routes(), code, "POST", fmt.Sprintf("/api/books/%d/suggest/memoir", bid), nil, 200)
	if err := json.Unmarshal(data, &result); err != nil || result.Text != source || result.Cover != "远山" {
		t.Fatalf("短篇应留下原话和封面，去掉猜测的季节 %+v %v", result, err)
	}
}

func TestDesignedPublication(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	const story = "家门口有条河。"
	const trip = "我和爹坐了一宿硬座。"
	const caption = "武昌站 & 爹"
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 12, 18))); err != nil {
		t.Fatal(err)
	}
	selectEntry := func(kind, body string, data []byte) string {
		t.Helper()
		id, err := s.add(t.Context(), bid, kind, body, data)
		if err != nil {
			t.Fatal(err)
		}
		item := fmt.Sprintf("%s/entries/%d", path, id)
		request(t, h, code, "PATCH", item, map[string]any{"selected": true, "excerpt": body}, 204)
		return item
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, _ := io.ReadAll(r.Body)
		if !bytes.Contains(in, []byte("照片 1 的图注")) || bytes.Contains(in, []byte("data:image")) {
			t.Error("写稿时只需讲述者选中的图注")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"【装帧】织锦\n【题记】家门口有条河。\n序言\n我想起了那条河。\n【章】河边\n家门口有条河。\n【章】车上\n我和爹坐了一宿硬座。\n【配图】1|我和爹坐了一宿硬座"}}]}`)
	}))
	s.model = textModel{protocol: "openai_chat", baseURL: model.URL, name: "demo", key: "demo"}
	item := selectEntry("photo", caption, photo.Bytes())
	// 只有一张照片时，不能把“武昌站 & 爹”写成一段从未讲过的经历。
	request(t, h, code, "POST", path+"/suggest/draft", nil, 400)
	selectEntry("text", story+"娘在河边洗衣裳，我蹲在上面拿两根小树枝，等一条小鱼从石头缝里钻出来。等到娘把衣裳都捶完了，我那两根树枝还空着。河对岸有个碾米的地方。那时候没有桥，来来去去靠一只木船。爹从船上卸下米袋，隔着老远就往我这边看。我只要看见那顶草帽，就知道该回家拿碗了。", nil)
	selectEntry("text", trip+"我爸送我去武汉念大学。车一开，我扒着窗子看外头。后来窗子里只剩下我自己的脸，眼皮就沉了。", nil)
	request(t, h, code, "PATCH", path, map[string]string{"draft": "原来的短篇。"}, 200)
	var proposal struct{ Text, Notice string }
	if err := json.Unmarshal(request(t, h, code, "POST", path+"/suggest/memoir", nil, 200), &proposal); err != nil {
		t.Fatal(err)
	}
	model.Close() // 采用、导出和改字都不需要再次访问模型。
	if !strings.Contains(proposal.Notice, "织锦") || !strings.HasPrefix(proposal.Text, "题记\n\n"+story) || strings.Contains(proposal.Text, "【") {
		t.Fatalf("手机收到的建议稿不便直接修改 %+v", proposal)
	}
	epub := func() (string, string, string) {
		t.Helper()
		data := request(t, h, code, "GET", path+"/export/epub", nil, 200)
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		read := func(name string) string {
			t.Helper()
			f, err := reader.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		return read("book.xhtml"), read("nav.xhtml"), read("cover.svg")
	}
	body, _, cover := epub()
	if !strings.Contains(body, "原来的短篇。") || !strings.Contains(cover, styles["水岸"].Paper) {
		t.Fatal("还没采用建议稿就改变了现稿")
	}
	edited := strings.Replace(proposal.Text, "河边", "河边 <老家>", 1)
	request(t, h, code, "PATCH", path, map[string]string{"draft": edited}, 200)
	body, nav, cover := epub()
	if !strings.Contains(cover, styles["织锦"].Paper) || !strings.Contains(nav, "第一章　河边 &lt;老家&gt;") ||
		!strings.Contains(nav, "第二章　车上") || !strings.Contains(body, "epigraph") ||
		strings.Count(body, "<figure>") != 1 || !strings.Contains(body, "<p>"+trip+"</p>\n<figure>") ||
		!strings.Contains(body, "武昌站 &amp; 爹") || strings.Contains(nav, "#album") {
		t.Fatalf("没有按采用的书稿生成封面、目录和配图 %s %s", body, nav)
	}
	if _, err := exec.LookPath("typst"); err == nil {
		request(t, h, code, "GET", path+"/export/pdf", nil, 200)
	}
	request(t, h, code, "PATCH", path, map[string]string{"draft": strings.Replace(edited, trip, "那晚我和爹坐硬座。", 1)}, 200)
	body, nav, _ = epub()
	if !strings.Contains(nav, "#album") || strings.Count(body, "<figure>") != 1 {
		t.Fatal("原文修改后应把选中的照片保留在书末")
	}
	request(t, h, code, "PATCH", item, map[string]bool{"selected": false}, 204)
	body, _, _ = epub()
	if strings.Contains(body, "<figure>") || strings.Contains(body, "武昌站") {
		t.Fatal("撤回的照片或图注出现在书稿里")
	}
}

func TestLayoutOnly(t *testing.T) {
	s := database(t)
	code, bid := trial(t, s)
	path := fmt.Sprintf("/api/books/%d", bid)
	h := s.routes()
	const draft = "我还记得那条小路。\n\n  娘把这块布给了我。"
	request(t, h, code, "PATCH", path, map[string]string{"draft": draft}, 200)
	id, err := s.add(t.Context(), bid, "text", "另外一条没写进现稿的往事。", nil)
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, code, "PATCH", fmt.Sprintf("%s/entries/%d", path, id), map[string]bool{"selected": true}, 204)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, _ := io.ReadAll(r.Body)
		if bytes.Contains(in, []byte("另外一条")) || !bytes.Contains(in, []byte("那条小路")) {
			t.Error("只排版时不应把其他往事带进请求")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"【装帧】远山\n【章】山路\n这是一段多写的正文。"}}]}`)
	}))
	defer model.Close()
	s.model = textModel{protocol: "openai_chat", baseURL: model.URL, name: "demo", key: "demo"}
	var suggestion struct{ Text string }
	in := map[string]string{"instruction": "只排版，用远山。"}
	if err := json.Unmarshal(request(t, h, code, "POST", path+"/suggest/memoir-revision", in, 200), &suggestion); err != nil || suggestion.Text != draft {
		t.Fatalf("只排版不应有任何文字变化 %q %v", suggestion.Text, err)
	}
	request(t, h, code, "PATCH", path, map[string]string{"draft": suggestion.Text}, 200)
	var style string
	if err := s.db.QueryRow(t.Context(), "SELECT design->>'style' FROM books WHERE id=$1", bid).Scan(&style); err != nil || style != "远山" {
		t.Fatalf("只排版的设计没有采用 %s %v", style, err)
	}
}
