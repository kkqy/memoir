package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 一条记忆对应一次讲述。Source 是原话编号，Anchor 是这一话题最初的讲述。
type memoryLine struct {
	Source, Anchor int64
	Topic, Text    string
}

// 模型始终按讲述顺序读文档。即使今天补充的是几个月前的事，也只在末尾追加。
func memoryDocument(memories []memory, before int64) []memoryLine {
	// 时间线按生平年份排，文档按消息顺序排。同一话题的起点总在补充之前。
	rows := slices.Clone(memories)
	slices.SortFunc(rows, func(a, b memory) int { return cmp.Compare(a.Source, b.Source) })
	topics := make(map[int64]string)
	var doc []memoryLine
	for _, m := range rows {
		if before != 0 && m.Source >= before {
			break
		}
		if (m.State != "recorded" && m.State != "confirmed") || m.Text == "" {
			continue
		}
		if m.Topic != "" {
			topics[m.Source] = m.Topic
		}
		anchor := cmp.Or(m.TopicSource, m.Source)
		line := memoryLine{Source: m.Source, Anchor: m.Source, Text: m.Text}
		// 话题起点被移出或更正后，补充句回到各自原话，避免沿用失效的称呼。
		if topic := topics[anchor]; topic != "" {
			line.Anchor, line.Topic, line.Text = anchor, topic, cmp.Or(m.Summary, m.Text)
		}
		doc = append(doc, line)
	}
	return doc
}

type paragraph struct {
	ID      int64   `json:"id"`
	Text    string  `json:"text"`
	Sources []int64 `json:"sources"`
}

// 手机上把同一话题的句子连起来，每句都能单独对照原话、修改或移出。
func paragraphs(doc []memoryLine) []paragraph {
	out := make([]paragraph, 0, len(doc))
	positions := make(map[int64]int)
	for _, line := range doc {
		at, ok := positions[line.Anchor]
		if !ok {
			at = len(out)
			positions[line.Anchor] = at
			out = append(out, paragraph{ID: line.Anchor})
		}
		p := &out[at]
		if end, _ := utf8.DecodeLastRuneInString(p.Text); p.Text != "" && !strings.ContainsRune("。！？…!?；”」", end) {
			p.Text += "。"
		}
		p.Text += line.Text
		p.Sources = append(p.Sources, line.Source)
	}
	return out
}

// 短文档整份发送。长文档保留稳定的开头、最近整理的段落和再次提到的旧事。
// 预算按字符估算，只限制本轮送给模型的副本，手机仍能读到全部段落。
const (
	documentBudget  = 16000
	documentHeading = "讲述者的记忆文档\n"
)

// 连同话题、括号和换行一起计数。
func (p memoryLine) size() int {
	return utf8.RuneCountInString(p.Text) + utf8.RuneCountInString(cmp.Or(p.Topic, "原话")) + 3
}

func interviewDocument(doc []memoryLine, line string) []memoryLine {
	total := utf8.RuneCountInString(documentHeading)
	for _, p := range doc {
		total += p.size()
	}
	if total <= documentBudget {
		return doc
	}
	first, last := 0, len(doc)
	left := documentBudget - utf8.RuneCountInString(documentHeading)
	for first < last && left-doc[first].size() >= documentBudget/2 {
		left -= doc[first].size()
		first++
	}
	for last > first && left-doc[last-1].size() >= documentBudget/4 {
		last--
		left -= doc[last].size()
	}

	pairs := map[string]bool{}
	var prev rune
	for _, r := range line {
		if unicode.Is(unicode.Han, prev) && unicode.Is(unicode.Han, r) {
			pairs[string([]rune{prev, r})] = true
		}
		prev = r
	}
	for _, word := range []string{"我在", "我去", "那年", "那次", "那回", "时候", "说过", "今天", "记得", "我们", "我想", "后来", "那时", "了一", "以前", "一年", "当年", "那个"} {
		delete(pairs, word)
	}
	var matches []memoryLine
	for i := last - 1; i >= first; i-- {
		p := doc[i]
		if p.size() > left {
			continue
		}
		for pair := range pairs {
			if strings.Contains(p.Text, pair) || strings.Contains(p.Topic, pair) {
				matches = append(matches, p)
				left -= p.size()
				break
			}
		}
	}
	slices.Reverse(matches)
	out := append(slices.Clone(doc[:first]), matches...)
	return append(out, doc[last:]...)
}

func writeDocument(prompt *strings.Builder, doc []memoryLine) {
	prompt.WriteString(documentHeading)
	for _, p := range doc {
		fmt.Fprintf(prompt, "【%s】%s\n", cmp.Or(p.Topic, "原话"), p.Text)
	}
}
