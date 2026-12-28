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

func words(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) {
			return -1
		}
		return r
	}, s)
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
	revision := strings.HasSuffix(part, "revision")
	var instruction, note, original string
	switch part {
	case "notes":
		instruction = prompts.Notes
	case "draft", "revision", "memoir", "memoir-revision":
		instruction = prompts.Draft
		if revision {
			if strings.TrimSpace(b.Draft) == "" {
				problem(w, 400, "请先保存一份书稿，再根据现稿修订。")
				return
			}
			var in struct{ Instruction string }
			if r.ContentLength != 0 && !receive(w, r, &in) {
				return
			}
			note = strings.TrimSpace(in.Instruction)
			if strings.HasPrefix(note, "只排版") {
				original = b.Draft
				instruction = prompts.Design + "\n\n" + layoutFormat
				break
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
	var pictures []photoRef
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
		if original != "" && !isPhoto {
			continue
		}
		if part != "notes" && !isPhoto {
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
			} else if caption := strings.TrimSpace(body); caption != "" {
				pictures = append(pictures, photoRef{id: id, caption: caption})
				fmt.Fprintf(&input, "照片 %d 的图注（仅供配图）　%s\n", len(pictures), caption)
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
	// 图注用于配图，不能单凭一张照片起草经历。
	if part == "draft" && len(quotes) == 0 {
		problem(w, 400, "请从聊天里选一段您讲过的往事。选好的照片和图注会一起放进书里。")
		return
	}
	if original == "" && auto && (input.Len() == 0 || len(quotes) == 0 && part == "memoir") {
		problem(w, 400, "还没有可以写进书里的往事。可以先和阿禾聊聊以前的事。")
		return
	}
	if input.Len() == 0 && original == "" {
		problem(w, 400, "请先在访谈中选择愿意使用的素材。")
		return
	}
	if model.key == "" {
		send(w, 200, map[string]string{"text": strings.Join(quotes, "\n\n")})
		return
	}
	material := strings.Join(quotes, "\n")
	if part == "notes" {
		material = input.String()
	}
	if revision {
		material += "\n" + b.Draft + "\n" + note
		quotes = append(quotes, b.Draft)
		fmt.Fprintf(&input, "\n本人改过的现稿\n%s\n", b.Draft)
		if note != "" {
			fmt.Fprintf(&input, "\n本人这次的修订要求\n%s", note)
		}
	}
	short := part != "notes" && len([]rune(material)) <= 160
	if part != "notes" && original == "" {
		format := designFormat
		if short {
			format = shortDesignFormat
		}
		instruction += "\n\n" + prompts.Design + "\n\n" + format
	}
	if len(photos) > 0 {
		instruction += "\n图像按编号附在材料后面。"
	}
	answer, err := model.generate(r.Context(), instruction, input.String(), photos...)
	if err != nil {
		problem(w, 502, "暂时无法整理，原稿没有改动。")
		return
	}
	var layout bookDesign
	usedOriginal := false
	if part != "notes" {
		// 短篇只摘录原话。试写一句夜车经历时，模型曾凭空加上“那年冬天”。
		raw := answer
		answer, layout = readDesign(answer, original, quotes, pictures)
		if short && !revision && len(quotes) > 0 {
			source := words(material)
			for _, line := range draftLines(answer) {
				if !strings.Contains(source, words(line)) {
					answer, layout = readDesign(raw, strings.Join(quotes, "\n\n"), quotes, pictures)
					usedOriginal = true
					break
				}
			}
		}
		if original != "" && layout.Style == "" && len(layout.After) == 0 {
			problem(w, 422, "这次没有选好版式，原稿没有改动。")
			return
		}
		if answer == "" {
			problem(w, 422, "这次没能整理出正文，请再试一次。")
			return
		}
	}
	if original == "" && !groundedDraft(material, answer) {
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
	result := map[string]string{"text": answer}
	if part != "notes" {
		preview := map[string]any{}
		if layout.Style != "" || len(layout.After) > 0 {
			if layout.Style == "" {
				layout.Style = "水岸"
			}
			preview["layout"] = layout
			preview["keys"] = designKeys(answer, b.Draft)
			result["cover"] = layout.Style
			result["notice"] = "选用了「" + layout.Style + "」封面。请核对人名、年份和原话，采用后才会保存。"
			if original != "" {
				result["notice"] = "保留了全部原文。采用后将使用「" + layout.Style + "」封面。"
				if len(layout.After) > 0 {
					result["placement"] = fmt.Sprintf("有 %d 张照片会放在对应的故事旁。", len(layout.After))
				} else if len(pictures) > 0 {
					result["placement"] = "没找到能对应的段落，照片放在书末。"
				}
			}
		}
		if usedOriginal {
			result["notice"] = "有些细节跟原话对不上，已换回您的原话。请核对后再保存。"
		}
		if _, err := s.db.Exec(r.Context(), "UPDATE books SET proposed_design=$1 WHERE id=$2", preview, b.ID); err != nil {
			internalError(w, err)
			return
		}
	}
	send(w, 200, result)
}
