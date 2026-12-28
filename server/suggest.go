package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"
)

var (
	factNumber    = regexp.MustCompile(`[0-9]{2,}年|[0-9]+(?:月|日|号|岁)`)
	quotation     = regexp.MustCompile(`[“「"]([^”」"\n]+)[”」"]`)
	tentativeDate = regexp.MustCompile(`^(?:我记得是|好像是|大概是|可能是|是)?[\s　]*[0-9０-９一二两三四五六七八九〇零○]{2,4}[\s　]*年吧[，,。 ]+`)
)

// 只比对本人明确说出的事件和年份。不同时期都可能工作或上学，同一类经历可以有多个年份。
func eventYears(text string) map[string]map[string]bool {
	years := make(map[string]map[string]bool)
	add := func(event, year string) {
		if years[event] == nil {
			years[event] = make(map[string]bool)
		}
		years[event][year] = true
	}
	text = quotedSpeech.ReplaceAllString(text, "")
	for _, birth := range myBirth.FindAllStringSubmatch(text, -1) {
		add("出生", strings.Join(birth[1:], ""))
	}
	for _, action := range myActivity.FindAllStringSubmatch(text, -1) {
		if strings.ContainsAny(action[3], unclearSubject) {
			continue
		}
		add(schoolPhrase.ReplaceAllString(action[4], "上$1"), action[1]+action[2])
	}
	return years
}

// 同一日期可以用汉字或阿拉伯数字表达。引语可以调整标点，不能替本人添一句话。
func groundedDraft(source, draft string) bool {
	raw, out := normalizeNumbers(source), normalizeNumbers(draft)
	facts := map[string]bool{}
	for _, word := range factNumber.FindAllString(raw, -1) {
		facts[word] = true
	}
	for _, word := range factNumber.FindAllString(out, -1) {
		if !facts[word] {
			return false
		}
	}
	// 进厂、结婚的年份即使都在原话里，也不能互换。
	original := eventYears(raw)
	for event, years := range eventYears(out) {
		known := original[event]
		if known == nil {
			continue
		}
		for year := range years {
			if !known[year] {
				return false
			}
		}
	}
	words := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsPunct(r) {
				return -1
			}
			return r
		}, s)
	}
	raw = words(raw)
	for _, quote := range quotation.FindAllStringSubmatch(out, -1) {
		if !strings.Contains(raw, words(quote[1])) {
			return false
		}
	}
	return true
}

func (s *server) suggest(w http.ResponseWriter, r *http.Request, b book) {
	model := s.currentServices().model
	part := r.PathValue("part")
	auto := part == "memoir" || part == "memoir-revision"
	if model.key == "" && part != "memoir" {
		problem(w, 503, "还没有启用文字模型，可以先自己写。")
		return
	}
	prompts := model.prompts.effective()
	var instruction string
	switch part {
	case "notes":
		instruction = prompts.Notes
	case "draft", "revision", "memoir", "memoir-revision":
		instruction = prompts.Draft
		if strings.HasSuffix(part, "revision") {
			if strings.TrimSpace(b.Draft) == "" {
				problem(w, 400, "请先保存一份书稿，再根据现稿修订。")
				return
			}
			instruction += "\n" + prompts.Revision
		}
	default:
		problem(w, 404, "找不到这项操作。")
		return
	}
	// 本人只摘录一部分时，自动整理也只能用这一部分。照片须单独选入。
	rows, err := s.db.Query(r.Context(), `SELECT e.id,CASE WHEN e.selected THEN COALESCE(e.excerpt,m.body,e.corrected,e.body)
		ELSE m.body END,e.kind='photo',CASE WHEN $3 THEN e.photo END FROM entries e LEFT JOIN memories m ON m.source=e.id
		WHERE e.book_id=$1 AND e.kind<>'question' AND (m.source IS NULL OR m.state IN ('recorded','confirmed'))
		AND (e.selected OR ($2 AND e.kind<>'photo' AND m.source IS NOT NULL))
		ORDER BY CASE WHEN $2 THEN NULLIF(m.event_year,0) END,e.id`, b.ID, auto, part == "notes")
	if err != nil {
		internalError(w, err)
		return
	}
	defer rows.Close()
	var input strings.Builder
	var photos [][]byte
	var quotes []string
	for rows.Next() {
		var id int64
		var body string
		var isPhoto bool
		var photo []byte
		if err := rows.Scan(&id, &body, &isPhoto, &photo); err != nil {
			internalError(w, err)
			return
		}
		if part != "notes" {
			// “八三年吧，我去武汉念大学”只取确定的经历，不把猜测写成时间。
			body = tentativeDate.ReplaceAllString(body, "")
		}
		if part == "notes" && (len(photo) > 0 || strings.TrimSpace(body) != "") {
			fmt.Fprintf(&input, "〔%d〕", id)
		}
		if isPhoto {
			// 照片可以拿来聊和核对笔记，写书时只用本人给的图注。
			if part == "notes" {
				photos = append(photos, photo)
				fmt.Fprintf(&input, "照片 %d 的说明　%s\n", len(photos), body)
			} else if strings.TrimSpace(body) != "" {
				fmt.Fprintf(&input, "本人写的图注（仅供核对）　%s\n", body)
			}
		} else if strings.TrimSpace(body) != "" {
			quotes = append(quotes, body)
			fmt.Fprintln(&input, body)
		}
	}
	if err := rows.Err(); err != nil {
		internalError(w, err)
		return
	}
	if auto && (input.Len() == 0 || (len(quotes) == 0 && model.key == "")) {
		problem(w, 400, "还没有可以写进书里的往事。可以先和阿禾聊聊以前的事。")
		return
	}
	if input.Len() == 0 {
		problem(w, 400, "请先在访谈中选择愿意使用的素材。")
		return
	}
	if model.key == "" {
		send(w, 200, map[string]string{"text": strings.Join(quotes, "\n\n")})
		return
	}
	material := input.String()
	if strings.HasSuffix(part, "revision") {
		var in struct{ Instruction string }
		if r.ContentLength != 0 && !receive(w, r, &in) {
			return
		}
		material += "\n" + b.Draft + "\n" + in.Instruction
		fmt.Fprintf(&input, "\n本人改过的现稿\n%s\n", b.Draft)
		if note := strings.TrimSpace(in.Instruction); note != "" {
			fmt.Fprintf(&input, "\n本人这次的修订要求\n%s", note)
		}
	}
	if len(photos) > 0 {
		instruction += "\n图像按编号附在材料后面。"
	}
	answer, err := model.generate(r.Context(), instruction, input.String(), photos...)
	if err != nil {
		problem(w, 502, "暂时无法整理，原稿没有改动。")
		return
	}
	if !groundedDraft(material, answer) {
		if (part == "draft" || part == "memoir") && len(quotes) != 0 {
			send(w, 200, map[string]string{
				"text":   strings.Join(quotes, "\n\n"),
				"notice": "有些时间或引语跟原话对不上。先给您看原话，改好再保存。",
			})
		} else {
			problem(w, 422, "有些时间或引语跟原话对不上。这次没有改动，您可以再整理一次。")
		}
		return
	}
	send(w, 200, map[string]string{"text": answer})
}
