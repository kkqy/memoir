package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed art/*.svg
var covers embed.FS

type coverStyle struct {
	Ink, Accent, Paper string
	art                string
}

var styles = map[string]coverStyle{
	"水岸": {"#143d3b", "#b5452b", "#f9f4e5", "art/water.svg"},
	"远山": {"#19354b", "#a54c2d", "#f8f0e1", "art/mountains.svg"},
	"织锦": {"#202f54", "#a33643", "#f7eed9", "art/weave.svg"},
}

// 两种格式使用同一份目录、正文和配图顺序。排版器只读本人已保存的文字。
type publication struct {
	Title, Epigraph string
	Style           coverStyle
	Contents, Short bool
	Sections        []bookSection
	photos          []illustration
}

type bookSection struct {
	ID, Label, Title string
	Blocks           []bookBlock
}

type bookBlock struct {
	Text, Image string
}

type illustration struct {
	Name, Caption string
	after         string
	data          []byte
}

func arrange(b book, photos []illustration) publication {
	style, ok := styles[b.design.Style]
	if !ok {
		style = styles["水岸"]
	}
	p := publication{Title: b.Title, Style: style, photos: photos}
	lines := draftLines(b.Draft)
	if len(lines) >= 3 && lines[0] == "题记" {
		p.Epigraph = lines[1]
		lines = lines[2:]
	}
	p.Short = len(lines) <= 5 && len([]rune(strings.Join(lines, ""))) <= 160
	// 只有在文中能找到唯一对应段落的照片才随文排入，其余留在书末。
	occurrences := make(map[string]int)
	for _, line := range lines {
		occurrences[textKey(line)]++
	}
	inline := make(map[string][]bookBlock)
	album := bookSection{ID: "album", Title: "照片"}
	for _, pic := range photos {
		block := bookBlock{Image: pic.Name, Text: pic.Caption}
		if occurrences[pic.after] == 1 {
			inline[pic.after] = append(inline[pic.after], block)
		} else {
			album.Blocks = append(album.Blocks, block)
		}
	}
	for _, line := range lines {
		label, title := heading(line)
		if len(p.Sections) == 0 || title != "" {
			p.Sections = append(p.Sections, bookSection{
				ID: fmt.Sprintf("section-%d", len(p.Sections)+1), Label: label, Title: title,
				Blocks: []bookBlock{},
			})
		}
		if title != "" {
			continue
		}
		section := &p.Sections[len(p.Sections)-1]
		section.Blocks = append(section.Blocks, bookBlock{Text: line})
		section.Blocks = append(section.Blocks, inline[textKey(line)]...)
	}
	p.Contents = len(p.Sections) > 1
	if len(album.Blocks) > 0 {
		p.Sections = append(p.Sections, album)
	}
	return p
}

func (s *server) export(w http.ResponseWriter, r *http.Request, b book) {
	format := r.PathValue("format")
	if format != "epub" && format != "pdf" {
		problem(w, 404, "请选择 EPUB 或 PDF。")
		return
	}
	if strings.TrimSpace(b.Draft) == "" {
		problem(w, 400, "请先保存书稿正文。")
		return
	}
	var photos []illustration
	rows, err := s.db.Query(r.Context(), `SELECT e.id,COALESCE(e.excerpt,m.body,e.corrected,e.body),e.photo
		FROM entries e LEFT JOIN memories m ON m.source=e.id
		WHERE e.book_id=$1 AND e.selected AND e.kind='photo'
		AND (m.source IS NULL OR m.state IN ('recorded','confirmed')) ORDER BY e.id`, b.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var pic illustration
		if err := rows.Scan(&id, &pic.Caption, &pic.data); err != nil {
			internalError(w, err)
			return
		}
		ext := "jpg"
		if http.DetectContentType(pic.data) == "image/png" {
			ext = "png"
		}
		pic.Name = fmt.Sprintf("photo-%d.%s", id, ext)
		ref := photoRef{id: id, caption: strings.TrimSpace(pic.Caption)}
		pic.after = b.design.After[ref.key()]
		photos = append(photos, pic)
	}
	if err := rows.Err(); err != nil {
		internalError(w, err)
		return
	}
	p := arrange(b, photos)
	var data []byte
	var mime string
	switch format {
	case "epub":
		mime = "application/epub+zip"
		data, err = p.epub(b.ID)
	case "pdf":
		mime = "application/pdf"
		data, err = p.pdf(r.Context())
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			problem(w, 503, "这台服务器还未安装排版程序。")
			return
		}
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="memoir-%d.%s"`, b.ID, format))
	w.Write(data)
}

func xmlText(s string) string {
	var result strings.Builder
	xml.EscapeText(&result, []byte(s))
	return result.String()
}

// 封面在两种格式中共用。长书名按字数平分各行，同时缩小字号。
func (p publication) artwork() (cover, mark []byte, err error) {
	art, err := covers.ReadFile(p.Style.art)
	if err != nil {
		return nil, nil, err
	}
	mark, err = covers.ReadFile(strings.TrimSuffix(p.Style.art, ".svg") + "-mark.svg")
	if err != nil {
		return nil, nil, err
	}
	var svg bytes.Buffer
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" width="740" height="1050" viewBox="0 0 740 1050">
<title>%s</title>
<rect width="740" height="1050" fill="%s"/>
<rect x="42" y="42" width="656" height="966" stroke="%s" stroke-width="1.8" fill="none"/>
<g fill="%s" text-anchor="middle" font-family="Noto Serif CJK SC, Songti SC, SimSun, serif">
<path d="M173 139H241 M499 139H567 M312 931H354 M386 931H428" stroke="%s" stroke-width="1.5"/>
<path d="M370 923l8 8-8 8-8-8Z"/>
<text x="370" y="148" font-size="26">口　述　回　忆　录</text>
`, xmlText(p.Title), p.Style.Paper, p.Style.Ink, p.Style.Accent, p.Style.Accent)
	letters := []rune(p.Title)
	rows := min(5, (len(letters)+9)/10)
	var lines []string
	start, width := 0, 0
	for row := 1; row <= rows; row++ {
		end := row * len(letters) / rows
		if end < len(letters) {
			// 不把前引号留在行尾，也不让后半个书名号跑到下一行。
			if strings.ContainsRune("》】）」』”’>)]，。、！？：", letters[end]) {
				end++
			} else if strings.ContainsRune("《【（「『“‘<([", letters[end-1]) {
				end--
			}
		}
		lines = append(lines, strings.TrimSpace(string(letters[start:end])))
		width = max(width, end-start)
		start = end
	}
	size := min(72, 590/width, 210/rows)
	for i, line := range lines {
		y := 293 + size*7/20 + (i*2+1-rows)*size*13/20
		fmt.Fprintf(&svg, `<text x="370" y="%d" fill="%s" font-size="%d" font-weight="bold">%s</text>`,
			y, p.Style.Ink, size, xmlText(line))
	}
	svg.WriteString(`</g><g transform="translate(70 455) scale(0.66666667)">`)
	svg.Write(art)
	svg.WriteString("</g></svg>")
	return svg.Bytes(), mark, nil
}

//go:embed book.typ
var bookTemplate string

// 书稿以 JSON 数据传入，不作为 Typst 源码执行。
func (p publication) pdf(ctx context.Context) ([]byte, error) {
	if err := os.MkdirAll(".tmp", 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(".tmp", "memoir-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "book.json"), payload, 0600); err != nil {
		return nil, err
	}
	cover, mark, err := p.artwork()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "cover.svg"), cover, 0600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "mark.svg"), mark, 0600); err != nil {
		return nil, err
	}
	for _, pic := range p.photos {
		if err := os.WriteFile(filepath.Join(dir, pic.Name), pic.data, 0600); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, "typst", "compile", "--format", "pdf", "-", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(bookTemplate)
	return cmd.Output()
}
