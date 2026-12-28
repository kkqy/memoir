package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"
)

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
	cover, mark, err := p.artwork()
	if err != nil {
		return nil, err
	}
	if err = add("cover.svg", cover); err != nil {
		return nil, err
	}
	if err = add("mark.svg", mark); err != nil {
		return nil, err
	}
	if err = add("cover.xhtml", []byte(header+`<head><title>封面</title>
<style>body{margin:0;text-align:center;background:`+p.Style.Paper+`;height:100vh;display:flex;align-items:center;justify-content:center}img{max-width:100%;max-height:100vh}</style></head>
<body epub:type="cover"><img src="cover.svg" alt="`+title+`"/></body></html>`)); err != nil {
		return nil, err
	}
	css := fmt.Sprintf(`body{font-family:"Noto Serif CJK SC","Songti SC",serif;line-height:1.85;font-size:1.12em;margin:5%%}
h1,h2{font-weight:bold;color:%s;line-height:1.5;margin:1.4em 0 1em}h1{font-size:1.6em}h2{font-size:1.5em}
small{display:block;font-size:.65em;color:%s;letter-spacing:.16em;margin-bottom:.7em}
h1:after,h2:after{display:block;content:"";width:3.3em;height:.47em;background:url(mark.svg) no-repeat left center;background-size:contain;margin-top:.6em}
p{text-indent:2em;margin:0 0 .7em;orphans:2;widows:2}section+section,blockquote+section{page-break-before:always}
blockquote{margin:22%% 8%%;font-size:1.15em;line-height:2}
figure{margin:2em auto;text-align:center;page-break-inside:avoid;break-inside:avoid}
img{max-width:100%%;max-height:65vh}figcaption{font-size:.9em;margin:.7em 1em 0}
ol{padding:0;list-style-type:none}li{padding:.65em 0}a{text-decoration:none;color:inherit}
@media (prefers-color-scheme:dark){h1,h2,small{color:inherit}}`, p.Style.Ink, p.Style.Accent)
	var content, nav, images strings.Builder
	fmt.Fprintf(&content, "%s<head><title>%s</title><style>%s</style></head><body>", header, title, css)
	fmt.Fprintf(&nav, `%s<head><title>目录</title><style>%s</style></head><body><nav epub:type="toc"><h1>目录</h1><ol>`, header, css)
	if p.Epigraph != "" {
		fmt.Fprintf(&content, `<blockquote epub:type="epigraph" id="epigraph">%s</blockquote>`, xmlText(p.Epigraph))
	}
	for _, section := range p.Sections {
		name := xmlText(section.Title)
		if name == "" {
			name = title
		}
		fmt.Fprintf(&nav, `<li><a href="book.xhtml#%s">%s</a></li>`, section.ID, strings.TrimSpace(section.Label+"　"+name))
		fmt.Fprintf(&content, `<section id="%s">`, section.ID)
		if section.Label != "" {
			fmt.Fprintf(&content, "<h2><small>%s</small>%s</h2>", section.Label, name)
		} else {
			fmt.Fprintf(&content, "<h2>%s</h2>", name)
		}
		for _, block := range section.Blocks {
			text := xmlText(block.Text)
			if block.Image == "" {
				fmt.Fprintf(&content, "<p>%s</p>\n", text)
				continue
			}
			fmt.Fprintf(&content, `<figure><img src="%s" alt="照片"/>`, block.Image)
			if text != "" {
				fmt.Fprintf(&content, "<figcaption>%s</figcaption>", text)
			}
			content.WriteString("</figure>")
		}
		content.WriteString("</section>")
	}
	for i, pic := range p.photos {
		if err := add(pic.Name, pic.data); err != nil {
			return nil, err
		}
		fmt.Fprintf(&images, `<item id="p%d" href="%s" media-type="%s"/>`, i, pic.Name, http.DetectContentType(pic.data))
	}
	nav.WriteString("</ol></nav></body></html>")
	if err = add("nav.xhtml", []byte(nav.String())); err != nil {
		return nil, err
	}
	content.WriteString("</body></html>")
	if err = add("book.xhtml", []byte(content.String())); err != nil {
		return nil, err
	}
	toc := ""
	if p.Contents {
		toc = `<itemref idref="nav"/>`
	}
	opf := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="book-id" xml:lang="zh-CN">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="book-id">memoir-%d</dc:identifier><dc:title>%s</dc:title><dc:language>zh-CN</dc:language>
<meta property="dcterms:modified">%s</meta></metadata>
<manifest><item id="nav" properties="nav" href="nav.xhtml" media-type="application/xhtml+xml"/>
<item id="jacket" properties="cover-image" href="cover.svg" media-type="image/svg+xml"/>
<item id="ornament" href="mark.svg" media-type="image/svg+xml"/>
<item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>
<item id="body" href="book.xhtml" media-type="application/xhtml+xml"/>%s</manifest>
<spine><itemref idref="cover"/>%s<itemref idref="body"/></spine></package>`, id, title, time.Now().UTC().Format("2006-01-02T15:04:05Z"), images.String(), toc)
	if err = add("book.opf", []byte(opf)); err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
