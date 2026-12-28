package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// 标记供后端整理往事使用，聊天和通话只展示后面的回复。
const interviewFormat = `判断讲述者最后一句话的意思。只以讲述者说的为准，示例和阿禾说的都不算。
【忆】自己或家人的过去。顺着前文回答往事的细节也算，即使没说时间。
【疑】有具体、明显的常识矛盾。少见的经历和省略句不算。有疑点先听，不附和也不追问。
【聊】现在的事、习惯、提问、玩笑、假设或愿望等。
只输出一行，以【忆】【疑】【聊】中的一个标记开头，紧跟对本人说的话，不解释分类。`

var memoryPause = regexp.MustCompile(`^(?:(?:这|那)(?:段|件事|个|会儿))?我?(?:也|有点|真|实在)?(?:记不清|想不起来|记不得|想不起|想不清|不记得)了?$`)

// 讲述者可以在一句话的末尾直接控制访谈。语音转写有时没有标点。
// 消息原文保留在聊天里，要求略过的内容不再用于写稿。
func interviewCommand(text string) string {
	last := strings.TrimRight(strings.TrimSpace(text), "。！？…，,.!?")
	last = strings.TrimSuffix(last, "吧")
	topic := strings.TrimSuffix(last, "了")
	switch {
	case memoryPause.MatchString(last):
		return "没关系，咱们先放一放，想起来再说。"
	case strings.HasSuffix(last, "这事别写"), strings.HasSuffix(last, "这段别写"),
		strings.HasSuffix(last, "这段别问了"), strings.HasSuffix(last, "这段不要写进书里"):
		return "好，咱们略过这段。"
	case last == "换个话题", strings.HasSuffix(last, "咱们换个话题"), strings.HasSuffix(last, "我们换个话题"):
		return "好，换个话题。您想聊点什么？"
	case strings.HasSuffix(topic, "不想讲以前的事"), strings.HasSuffix(topic, "不想聊过去"),
		strings.HasSuffix(topic, "先不说这个"), strings.HasSuffix(topic, "不想聊这个"):
		return "好呀，咱们聊点别的。"
	case strings.HasSuffix(last, "先聊到这儿"), strings.HasSuffix(last, "先聊到这里"),
		last == "不聊了", last == "先不聊了", last == "今天不聊了":
		return "好，今天先到这儿。咱们下回再聊。"
	}
	return ""
}

type chatReply struct {
	text      string
	clarifies int64
}

// 语音只有在播完后才走到这里。被打断的问题不算已向本人核对。
func (s *server) keepReply(ctx context.Context, bid int64, reply chatReply) error {
	_, err := s.db.Exec(ctx, `INSERT INTO entries(book_id,kind,body,clarifies)
		VALUES ($1,'question',$2,NULLIF($3,0))`, bid, reply.text, reply.clarifies)
	return err
}

func clarification(text, concern string) string {
	switch concern {
	case "本人说刚才讲错了":
		return "好，刚才那句先不写。您能把这件事再说一遍吗？"
	case "需要分清更正的是哪一处":
		return "我怕把两件事弄混了。您能把想改的那件事单独讲一遍吗？"
	case "月日对不上日历":
		return "那天是几月几号来着？我怕把日子听岔了。"
	case "年龄可能没听清", "年龄和出生年份对不上":
		return "刚才说的岁数我没听准。那会儿您大概多大？"
	case "两次提到的出生年份不同", "出生年份与现在的年龄对不上":
		return "我想把您的出生年份记准。您是哪一年生的？"
	case "年份可能没听清", "年份还没想准", beforeBirth, "已发生的事说到了未来的年份":
		return "我怕把年份听岔了。您说的那件事，是哪一年呀？"
	}
	words := []rune(strings.TrimRight(text, "。.!！"))
	if len(words) > 24 {
		return "您又说起这件事了。我怕理解错，能再讲讲当时的情形吗？"
	}
	return "您说“" + string(words) + "”，我怕没听明白，当时是怎么回事呀？"
}

// 被提起的旧事即使已经离开最近几轮聊天，也能接着聊。只带入原话，不带书稿和猜测。
func (s *server) recall(ctx context.Context, bid, before int64, line string) (string, error) {
	runes := []rune(line)
	pairs := map[string]bool{}
	for i := 1; i < len(runes); i++ {
		if unicode.Is(unicode.Han, runes[i-1]) && unicode.Is(unicode.Han, runes[i]) {
			pairs[string(runes[i-1:i+1])] = true
		}
	}
	for _, word := range []string{"我在", "我去", "那年", "那次", "那回", "时候", "说过", "今天", "记得", "我们", "我想", "后来", "那时", "了一", "以前", "一年", "当年", "那个"} {
		delete(pairs, word)
	}
	if len(pairs) == 0 {
		return "", nil
	}
	rows, err := s.db.Query(ctx, `SELECT body FROM memories WHERE book_id=$1 AND source<$2
		AND state IN ('recorded','confirmed') ORDER BY source DESC`, bid, before)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var earlier strings.Builder
	found := 0
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return "", err
		}
		for pair := range pairs {
			if strings.Contains(body, pair) {
				fmt.Fprintln(&earlier, body)
				found++
				break
			}
		}
		if found == 4 {
			break
		}
	}
	return earlier.String(), rows.Err()
}

func (s *server) ask(ctx context.Context, b book, latest int64, photo []byte, model textModel) (chatReply, error) {
	type message struct {
		ID                                      int64
		Kind, Text, State, ParentState, Concern string
		Related, Clarifies                      int64
		Asked                                   bool
	}
	rows, err := s.db.Query(ctx, `SELECT e.id,e.kind,COALESCE(CASE WHEN p.state='pending' THEN p.body END,m.body,e.corrected,e.body),
		COALESCE(m.state,''),COALESCE(p.state,''),COALESCE(p.concern,''),COALESCE(m.related,0),
		COALESCE(e.clarifies,0),EXISTS(SELECT 1 FROM entries q WHERE q.clarifies=m.related)
		FROM entries e LEFT JOIN memories m ON m.source=e.id LEFT JOIN memories p ON p.source=m.related
		WHERE e.book_id=$1 AND e.id<=$2 ORDER BY e.id DESC LIMIT 16`, b.ID, latest)
	if err != nil {
		return chatReply{}, err
	}
	recent, err := pgx.CollectRows(rows, pgx.RowToStructByPos[message])
	if err != nil {
		return chatReply{}, err
	}
	if len(recent) == 0 {
		return chatReply{}, pgx.ErrNoRows
	}
	last := recent[0]
	if reply := interviewCommand(last.Text); reply != "" {
		return chatReply{text: reply}, nil
	}
	if privateLine(last.Text) || last.State == "excluded" {
		return chatReply{text: "好，咱们略过这段。"}, nil
	}
	if correctionLead.MatchString(last.Text) && notRecalled.MatchString(last.Text) {
		return chatReply{text: "没关系，刚才那句先放一放，想起来再说。"}, nil
	}
	if retractLast.MatchString(last.Text) {
		return chatReply{text: "没事，您慢慢想。"}, nil
	}
	if last.State == "repeat" && last.ParentState == "pending" && !last.Asked {
		return chatReply{text: clarification(last.Text, last.Concern), clarifies: last.Related}, nil
	}
	if last.State == "pending" || (last.State == "repeat" && last.ParentState == "pending") {
		return chatReply{text: "嗯，我在听。您慢慢讲。"}, nil
	}
	if last.State == "confirmed" && last.Related != 0 {
		return chatReply{text: "哦，明白了。我按您刚说的记。"}, nil
	}
	if last.State == "recorded" && myBirth.MatchString(normalizeNumbers(last.Text)) && len([]rune(last.Text)) <= 18 {
		return chatReply{text: "您小时候住的地方，是什么样的呀？"}, nil
	}
	if len(recent) > 1 && recent[1].Clarifies != 0 && isAffirmative(last.Text) {
		return chatReply{text: "嗯，听明白了。您接着说。"}, nil
	}
	var history strings.Builder
	if len(recent) == 16 {
		earlier, err := s.recall(ctx, b.ID, recent[len(recent)-1].ID, last.Text)
		if err != nil {
			return chatReply{}, err
		}
		if earlier != "" {
			fmt.Fprintf(&history, "本人从前提到的往事\n%s\n", earlier)
		}
	}
	for i := len(recent) - 1; i > 0; i-- {
		msg := recent[i]
		if msg.Kind == "question" {
			if i+1 == len(recent) {
				continue
			}
			from := recent[i+1]
			if from.State == "excluded" || from.State == "replaced" || from.State == "pending" || from.State == "confirmed" {
				continue
			}
		}
		if msg.Clarifies != 0 || msg.State == "pending" || msg.State == "excluded" || msg.State == "replaced" ||
			(msg.State == "repeat" && msg.ParentState != "recorded" && msg.ParentState != "confirmed") {
			continue
		}
		if msg.Kind != "question" && (interviewCommand(msg.Text) != "" || privateLine(msg.Text)) {
			continue
		}
		speaker := "讲述者"
		switch msg.Kind {
		case "question":
			speaker = "阿禾"
		case "photo":
			speaker = "讲述者发来照片，附言"
		}
		fmt.Fprintf(&history, "%s　%s\n", speaker, msg.Text)
	}
	text, label, err := model.interview(ctx, b, history.String(), last.Text, photo)
	if err != nil {
		return chatReply{}, err
	}
	if last.Text != "" && (last.State == "" || last.State == "recorded") && !casualToday(last.Text) {
		switch label {
		case "忆", "疑":
			state, concern := "recorded", ""
			if label == "疑" {
				state, concern = "pending", "需要再听本人说清楚"
				text = "嗯，我在听。您慢慢讲。"
			}
			_, err = s.db.Exec(ctx, `INSERT INTO memories(source,book_id,body,state,concern) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (source) DO UPDATE SET state=excluded.state,concern=excluded.concern
				WHERE memories.state='recorded'`, latest, b.ID, last.Text, state, concern)
		}
	}
	return chatReply{text: text}, err
}

var (
	labelMarker = regexp.MustCompile(`[【\[]([忆疑聊])[】\]]`)
	leading     = regexp.MustCompile(`肯定|一定很|想必|准是|是不是|看来|是怕|舍不得|是为了|是因为|是觉得|是专门|一定是|心里一定|一[夜宿]没睡|睡得真(?:香|安稳)`)
	greeting    = regexp.MustCompile(`^(早上好|早安|早啊|上午好|中午好|下午好|晚上好|您好|你好)`)
	resumeTopic = regexp.MustCompile(`接着|继续|上回|上次|那回|那次|说过|聊过|再讲|再聊`)
	pausedTopic = regexp.MustCompile(`咱们先放一放|咱们聊点别的|咱们略过这段|换个话题`)
)

func (m textModel) interview(ctx context.Context, b book, history, line string, photo []byte) (string, string, error) {
	var prompt strings.Builder
	if history != "" {
		fmt.Fprintf(&prompt, "此前的聊天记录\n%s", history)
	}
	if b.Notes != "" {
		fmt.Fprintf(&prompt, "\n本人保存的续聊笔记\n%s\n", b.Notes)
	}
	fmt.Fprintf(&prompt, "\n对方现在说：%s\n", line)
	cues := m.prompts.effective()
	turns := strings.Split(strings.TrimSpace(history), "\n")
	lastTurn := turns[len(turns)-1]
	answered := strings.HasSuffix(lastTurn, "？") || strings.HasSuffix(lastTurn, "?")
	// 例如今天去买菜，答“青菜和豆腐”时仍在聊今天，不要当成以前的经历。
	today := len(turns) > 1 && casualToday(turns[len(turns)-2]) && !pastHint.MatchString(lastTurn)
	past := pastHint.MatchString(normalizeNumbers(line))
	continuing := b.Notes != "" || strings.Contains(history, "本人从前提到的往事")
	guidance := cues.Chat
	switch {
	case len(photo) > 0:
		guidance = cues.Photo
	case continuing && resumeTopic.MatchString(line):
		guidance = cues.Resume
	case pausedTopic.MatchString(lastTurn) && !past:
		guidance += "\n对方刚才想放下原来的话题，顺着新话题聊，不再问那件事。"
	case past || answered && !today && !casualToday(line) && !greeting.MatchString(line):
		guidance = cues.FollowUp
	}
	// 固定风格和分类格式放在系统消息里，当前场景的要求紧跟这次对话。
	fmt.Fprintf(&prompt, "\n本轮接话要求（不是讲述者的原话）\n%s", guidance)
	system := cues.Interview + "\n\n" + interviewFormat
	reply, err := m.generate(ctx, system, prompt.String(), photo)
	if err != nil {
		return "", "", err
	}
	label := ""
	// 有些模型会把分类放在句尾。不能把它显示给讲述者或读进电话里。
	if match := labelMarker.FindStringSubmatch(reply); match != nil {
		label = match[1]
		reply = strings.TrimSpace(labelMarker.ReplaceAllString(reply, ""))
		if reply == "" {
			return "", "", errors.New("没有收到聊天回复")
		}
	}
	// 小模型实测会把上一轮问题原封不动地再问一遍，或代讲述者补充动机。
	// 遇到这些情况，顺着当前话题给出简短回应，避免再调一次模型拖慢通话。
	// 一轮里连问两句会让人不知道该回答哪句。留下最后一个完整问题。
	if questions := strings.TrimRight(reply, "？?"); questions != reply {
		if prev := strings.LastIndexAny(questions, "？?"); prev >= 0 {
			reply = strings.TrimLeft(questions[prev:], "？? ") + "？"
		}
	}
	cue := leading.FindString(reply)
	if rest, echo := strings.CutPrefix(reply, line); echo && strings.TrimSpace(rest) != "" && len([]rune(line)) > 5 {
		reply = strings.TrimSpace(rest)
	}
	if (cue != "" && !strings.Contains(line, cue)) || (reply == line && len([]rune(line)) > 5) ||
		strings.Contains(history, "阿禾　"+reply+"\n") {
		switch {
		case len(photo) > 0:
			reply = "您愿意讲讲这张照片吗？"
		case greeting.MatchString(line):
			reply = greeting.FindString(line) + "！这会儿正好聊几句。"
		case label == "忆" || past:
			reply = "那会儿，哪件小事您记得最清楚？"
			if strings.Contains(history, "阿禾　"+reply) {
				reply = "后来又发生了什么呀？"
			}
		default:
			reply = "嗯，咱们接着聊。"
		}
	}
	return reply, label, nil
}
