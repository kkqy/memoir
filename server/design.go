package main

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 模型只选内置风格和插图位置。书名、正文和图注都以本人最后保存的内容为准。
type bookDesign struct {
	Style string            `json:"style,omitempty"`
	After map[string]string `json:"after,omitempty"`
}

const designFormat = `只交付书稿，标记和紧随的文字在同一行。按以下顺序输出，尖括号内替换为实际内容：
【装帧】<水岸、远山、织锦三选一>
【题记】<本人讲述中逐字复制的一句话，60字以内，不能改字。可省略>
序言
<可省略的小序>
【章】<首章章名>
<同一时期的几件事，每个场景一段>
【章】<下一章章名>
<下一时期的几件事，分段写>
跨越多个人生阶段的书稿按此格式分章，至少两章，不写章号。只写一件事时，装帧之后直接写正文。
` + placementFormat

const shortDesignFormat = `这是一小段本人的讲述，保留原话，只整理重复、改口和标点，不扩写。不要序言、题记、章名或其他标题。
第一行只写【装帧】水岸、【装帧】远山、【装帧】织锦中的一项。下一行直接写正文。
` + placementFormat

const layoutFormat = `这次只给已定稿的书做装帧和配图。不得改写或重复书稿，不添加序言、题记和章节。第一行写【装帧】水岸、【装帧】远山、【装帧】织锦之一。
` + placementFormat

const placementFormat = `最后逐张选择配图。找出正文里直接叙述照片中那件事的段落，优先选择图注和原文中都有的动作、物件或地名。不要用题记、小序或概括全书的句子。
每行按“【配图】照片编号|正文中对应的连续原文”输出。竖线后逐字摘取该段中与照片最相关的8到20个字，必须是正文原文。不能确定时省略这张照片。`

type photoRef struct {
	id      int64
	caption string
}

// 关联的是段落内容，不是段号。前面增删段落不会让照片移到其他故事下面。
func textKey(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

func (p photoRef) key() string { return textKey(fmt.Sprintf("%d\n%s", p.id, p.caption)) }

func draftLines(text string) []string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// “采用并保存”和手改正文共用入口。整稿相同，或仍保留建议稿新增的段落，就能认出这份设计。
func designKeys(text, current string) []string {
	lines := draftLines(text)
	keys := []string{textKey(strings.Join(lines, "\n"))}
	old := make(map[string]bool)
	for _, line := range draftLines(current) {
		old[line] = true
	}
	for _, line := range lines {
		if !old[line] && line != "题记" && line != "序言" {
			keys = append(keys, textKey(line))
		}
	}
	return keys
}

var chapterTitle = regexp.MustCompile(`^(第[零〇一二三四五六七八九十百0-9]+章)[ 　：:]+(.+)$`)

// 手机直接显示可修改的中文章名，手写同样的标题也可进入目录。
func chapterNumber(n int) string {
	digits := []rune("一二三四五六七八九")
	if n >= 100 {
		return strconv.Itoa(n)
	}
	var out string
	if n >= 20 {
		out = string(digits[n/10-1])
	}
	if n >= 10 {
		out += "十"
	}
	if n%10 > 0 {
		out += string(digits[n%10-1])
	}
	return out
}

func heading(line string) (label, title string) {
	if parts := chapterTitle.FindStringSubmatch(line); parts != nil {
		return parts[1], parts[2]
	}
	if line == "序言" || line == "后记" {
		return "", line
	}
	return "", ""
}

// 有的模型会把整章写成一个长段。只在句末换行，保留整段引语和原有标点。
func splitProse(line string) []string {
	runes := []rune(line)
	if len(runes) <= 170 {
		return []string{line}
	}
	var paragraphs []string
	start, quoted := 0, false
	for i, ch := range runes {
		switch ch {
		case '“', '「':
			quoted = true
		case '”', '」':
			quoted = false
		case '"':
			quoted = !quoted
		}
		if !quoted && i-start >= 75 && len(runes)-i > 55 && strings.ContainsRune("。！？", ch) {
			paragraphs = append(paragraphs, string(runes[start:i+1]))
			start = i + 1
		}
	}
	return append(paragraphs, string(runes[start:]))
}

// 只排版时直接沿用原稿。写稿时把章节转成手机上可以核对和编辑的中文标题。
func readDesign(answer, original string, sources []string, pictures []photoRef) (string, bookDesign) {
	var lines []string
	design := bookDesign{After: make(map[string]string)}
	anchors := make(map[int]string)
	chapter := 0
	wantQuote := false
	for _, line := range draftLines(answer) {
		label, value, _ := strings.Cut(line, "】")
		value = strings.TrimSpace(value)
		if wantQuote && !strings.HasPrefix(line, "【") && line != "序言" {
			label, value = "【题记", line
		}
		wantQuote = false
		switch label {
		case "【装帧":
			if _, ok := styles[value]; ok {
				design.Style = value
			}
			continue
		case "【配图":
			number, excerpt, _ := strings.Cut(strings.ReplaceAll(value, "｜", "|"), "|")
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(number, "照片")))
			if err == nil && n > 0 && n <= len(pictures) {
				anchors[n-1] = strings.TrimSpace(excerpt)
			}
			continue
		case "【题记", "题记":
			wantQuote = value == ""
			value = strings.Trim(value, "“”「」\"")
			if len(lines) == 0 && value != "" && len([]rune(value)) <= 60 && slices.ContainsFunc(sources, func(s string) bool {
				return strings.Contains(s, value)
			}) {
				lines = append(lines, "题记", value)
			}
			continue
		case "【章":
			if value == "" {
				continue
			}
			if label, title := heading(value); label != "" {
				value = title
			}
			chapter++
			line = "第" + chapterNumber(chapter) + "章　" + value
		}
		// 有些模型会在配图标记后再抄一次图注。
		if len(anchors) == 0 || !slices.ContainsFunc(pictures, func(p photoRef) bool { return p.caption == line }) {
			lines = append(lines, splitProse(line)...)
		}
	}
	draft := strings.Join(lines, "\n\n")
	if original != "" {
		draft, lines = original, draftLines(original)
	}
	if len(lines) >= 3 && lines[0] == "题记" {
		lines = lines[2:]
	}
	// 模型提供的摘句必须来自唯一的正文段落。图注里若有更直接的原话，优先放在那一段。
	for n, excerpt := range anchors {
		if excerpt == "" {
			continue
		}
		picture := pictures[n]
		caption := []rune(picture.caption)
		matched := ""
		var direct []string
		for _, line := range lines {
			if _, title := heading(line); title != "" {
				continue
			}
			if strings.Contains(line, excerpt) {
				if matched != "" {
					matched = ""
					break
				}
				matched = line
			}
			for i := 0; i+8 <= len(caption); i++ {
				if strings.Contains(line, string(caption[i:i+8])) {
					direct = append(direct, line)
					break
				}
			}
		}
		if matched != "" {
			if len(direct) == 1 {
				matched = direct[0]
			}
			design.After[picture.key()] = textKey(matched)
		}
	}
	return draft, design
}
