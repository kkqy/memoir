package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 交给排版器的数据只包含已保存的正文、选中的照片及其说明。
type publication struct {
	Title      string
	Paragraphs []string
	Photos     []illustration
}

type illustration struct {
	Name, Caption string
	data          []byte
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
	p := publication{Title: b.Title, Photos: []illustration{}}
	for line := range strings.SplitSeq(b.Draft, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			p.Paragraphs = append(p.Paragraphs, line)
		}
	}
	rows, err := s.db.Query(r.Context(), `SELECT e.id,COALESCE(e.excerpt,m.body,e.body),e.photo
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
		p.Photos = append(p.Photos, pic)
	}
	if err := rows.Err(); err != nil {
		internalError(w, err)
		return
	}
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
	for _, pic := range p.Photos {
		if err := os.WriteFile(filepath.Join(dir, pic.Name), pic.data, 0600); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, "typst", "compile", "--format", "pdf", "-", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(bookTemplate)
	return cmd.Output()
}

func xmlText(s string) string {
	var result strings.Builder
	xml.EscapeText(&result, []byte(s))
	return result.String()
}

func (p publication) epub(id int64) ([]byte, error) {
	title := xmlText(p.Title)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	// EPUB 要求 mimetype 是首个条目，且不能压缩或带附加字段。
	first, err := z.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		return nil, err
	}
	if _, err = first.Write([]byte("application/epub+zip")); err != nil {
		return nil, err
	}
	add := func(name string, data []byte) error {
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err = add("META-INF/container.xml", []byte(`<?xml version="1.0" encoding="UTF-8"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
<rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)); err != nil {
		return nil, err
	}

	const header = `<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="zh-CN" lang="zh-CN">`
	var content, images strings.Builder
	fmt.Fprintf(&content, `%s<head><title>%s</title>
<style>body{line-height:1.8}p{text-indent:2em}h1,h2{text-align:center;margin:2em 0}figure{margin:1.8em auto;text-align:center;break-inside:avoid}img{max-width:100%%;max-height:80vh}figcaption{font-size:.9em}</style>
</head><body><h1>%s</h1>`, header, title, title)
	for _, para := range p.Paragraphs {
		fmt.Fprintf(&content, "<p>%s</p>\n", xmlText(para))
	}
	nav := header + `<head><title>目录</title></head><body><nav epub:type="toc"><h1>目录</h1><ol><li><a href="book.xhtml">` + title + `</a></li>`
	if len(p.Photos) > 0 {
		nav += `<li><a href="book.xhtml#album">照片</a></li>`
		content.WriteString(`<h2 id="album">照片</h2>`)
	}
	for i, pic := range p.Photos {
		if err := add(pic.Name, pic.data); err != nil {
			return nil, err
		}
		fmt.Fprintf(&images, `<item id="p%d" href="%s" media-type="%s"/>`, i, pic.Name, http.DetectContentType(pic.data))
		fmt.Fprintf(&content, `<figure><img src="%s" alt="照片 %d"/><figcaption>%s</figcaption></figure>`, pic.Name, i+1, xmlText(pic.Caption))
	}
	if err = add("nav.xhtml", []byte(nav+"</ol></nav></body></html>")); err != nil {
		return nil, err
	}
	content.WriteString("</body></html>")
	if err = add("book.xhtml", []byte(content.String())); err != nil {
		return nil, err
	}
	opf := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="book-id" xml:lang="zh-CN">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="book-id">memoir-%d</dc:identifier><dc:title>%s</dc:title><dc:language>zh-CN</dc:language>
<meta property="dcterms:modified">%s</meta></metadata>
<manifest><item id="nav" properties="nav" href="nav.xhtml" media-type="application/xhtml+xml"/>
<item id="body" href="book.xhtml" media-type="application/xhtml+xml"/>%s</manifest>
<spine><itemref idref="body"/></spine></package>`, id, title, time.Now().UTC().Format("2006-01-02T15:04:05Z"), images.String())
	if err = add("book.opf", []byte(opf)); err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
