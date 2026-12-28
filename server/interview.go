package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// 回复与本轮的记忆更新共用一次模型调用。只有第一行的口语部分可以展示或朗读。
const interviewFormat = `每次只输出两行。第一行只写给讲述者的口语回应。第二行写【话题名】本次新增的记忆。
没有新增的往事、闲聊、玩笑、愿望、提问、只发照片没有说明，第二行只写【聊】。明显有常识矛盾时第二行只写【疑】，先不附和也不追问。少见的经历和省略句不算。
例如已有【河边的童年】小时候我家住在河边。本人说“常去摸鱼”，输出
您是怎么摸鱼的呀？
【河边的童年】我常去河里摸鱼。
本人说“毕业后去了武汉读大学”，输出
您读的什么专业呀？
【大学生活】毕业后，我去武汉上大学。
本人问“还记得我小时候住哪儿吗”，输出
您跟我说过小时候家住在河边。
【聊】`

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
		WHERE e.book_id=$1 AND e.id<=$2
			AND (e.kind<>'question' OR e.created_at>(SELECT last_review FROM books WHERE id=$1))
		ORDER BY e.id DESC LIMIT 3`, b.ID, latest)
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
	if len(recent) > 1 && recent[1].Clarifies != 0 && isAffirmative(last.Text) {
		return chatReply{text: "嗯，听明白了。您接着说。"}, nil
	}
	// 从数据库读取本轮开始前的文档。通话复用连接，仍能看见上一句话的更新。
	memories, err := s.timeline(ctx, b.ID)
	if err != nil {
		return chatReply{}, err
	}
	doc := interviewDocument(memoryDocument(memories, latest), last.Text)
	var history strings.Builder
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
		if msg.Clarifies != 0 || msg.State == "pending" || msg.State == "excluded" || msg.State == "replaced" || msg.State == "repeat" {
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
		words := []rune(msg.Text)
		if len(words) > 500 {
			words = words[len(words)-500:]
		}
		fmt.Fprintf(&history, "%s　%s\n", speaker, string(words))
	}
	turn, err := model.interview(ctx, b, doc, history.String(), last.Text, photo)
	if err != nil {
		return chatReply{}, err
	}
	reply := chatReply{text: turn.reply}
	if last.Text == "" || casualToday(last.Text) || last.State == "repeat" || last.State == "replaced" || (last.State == "" && nonliteral.MatchString(last.Text)) {
		return reply, nil
	}
	state, concern := "recorded", ""
	var topicSource int64
	switch turn.label {
	case "聊":
		// “聊聊我小时候吧”也能匹配时间词。撤掉本轮预记的往事，原话仍留在聊天里。
		if last.State == "recorded" {
			_, err = s.db.Exec(ctx, `DELETE FROM memories WHERE book_id=$1 AND source=$2
				AND state='recorded' AND birth_year=0 AND body=$3`, b.ID, latest, last.Text)
		}
		return reply, err
	case "疑":
		if last.State == "confirmed" {
			return reply, nil
		}
		state, concern = "pending", "需要再听本人说清楚"
		reply.text = "嗯，我在听。您慢慢讲。"
	case "忆":
		// 同名话题只保存一次，后面的句子引用当前文档里的起点。模型不能指定消息编号。
		for _, p := range doc {
			if turn.topic != "" && turn.topic == p.Topic {
				topicSource, turn.topic = p.Anchor, ""
				break
			}
		}
		// 照片可用来接话。讲述者说“我画的头像”并不代表画中人是本人，
		// 记忆里保留他的说明，不能把图片模型补出来的身份放进文档。
		if len(photo) > 0 {
			turn.summary = last.Text
			if topicSource == 0 && !strings.Contains(last.Text, turn.topic) {
				turn.topic = ""
			}
		}
	default:
		return reply, nil
	}
	_, err = s.db.Exec(ctx, `INSERT INTO memories(source,book_id,body,state,concern,summary,topic,topic_source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,0))
		ON CONFLICT (source) DO UPDATE SET
			state=CASE WHEN memories.state='confirmed' THEN memories.state ELSE excluded.state END,
			concern=excluded.concern,summary=excluded.summary,topic=excluded.topic,topic_source=excluded.topic_source
		WHERE memories.state IN ('recorded','confirmed') AND memories.body=excluded.body`,
		latest, b.ID, last.Text, state, concern, turn.summary, turn.topic, topicSource)
	return reply, err
}

type interviewTurn struct {
	reply, label, topic, summary string
}

var (
	memoryMarker = regexp.MustCompile(`[【\[]([^】\]\r\n]+)[】\]]`)
	leading      = regexp.MustCompile(`肯定|一定很|想必|准是|是不是|看来|是怕|舍不得|是为了|是因为|是觉得|是专门|一定是|心里一定|一[夜宿]没睡|睡得真(?:香|安稳)`)
	greeting     = regexp.MustCompile(`^(早上好|早安|早啊|上午好|中午好|下午好|晚上好|您好|你好)`)
	resumeTopic  = regexp.MustCompile(`接着|继续|上回|上次|那回|那次|说过|聊过|再讲|再聊`)
	pausedTopic  = regexp.MustCompile(`咱们先放一放|咱们聊点别的|咱们略过这段|换个话题`)
)

func (m textModel) interview(ctx context.Context, b book, doc []memoryLine, history, line string, photo []byte) (interviewTurn, error) {
	var prompt strings.Builder
	// 固定提示、记忆文档、本人笔记放在前面。轮换的近况和新输入放在末尾，以便复用前缀。
	writeDocument(&prompt, doc)
	if b.Notes != "" {
		fmt.Fprintf(&prompt, "\n本人保存的续聊笔记\n%s\n", b.Notes)
	}
	if history != "" {
		fmt.Fprintf(&prompt, "\n此前的聊天记录\n%s", history)
	}
	cues := m.prompts.effective()
	turns := strings.Split(strings.TrimSpace(history), "\n")
	lastTurn := turns[len(turns)-1]
	answered := questionLine.MatchString(lastTurn)
	// 例如今天去买菜，答“青菜和豆腐”时仍在聊今天，不要当成以前的经历。
	today := len(turns) > 1 && casualToday(turns[len(turns)-2]) && !pastHint.MatchString(lastTurn)
	past := pastHint.MatchString(normalizeNumbers(line))
	continuing := b.Notes != "" || len(doc) > 0
	guidance := cues.Chat
	switch {
	case len(photo) > 0:
		guidance = cues.Photo
	case questionLine.MatchString(line):
		guidance = cues.Chat + "\n对方这次在提问。优先用文档里的事实直接回答，没记下来就坦白说明。不要把问题或回答再次记成往事。"
	case continuing && resumeTopic.MatchString(line):
		guidance = cues.Resume
	case pausedTopic.MatchString(lastTurn) && !past:
		guidance += "\n对方刚才想放下原来的话题，顺着新话题聊，不再问那件事。"
	case past || answered && !today && !casualToday(line) && !greeting.MatchString(line):
		guidance = cues.FollowUp
	}
	// 固定风格和分类格式放在系统消息里，当前场景的要求紧跟这次对话。
	fmt.Fprintf(&prompt, "\n本轮接话要求（不是讲述者的原话）\n%s", guidance)
	fmt.Fprintf(&prompt, "\n对方现在说：%s\n", line)
	system := cues.Interview + "\n\n" + cues.Memory + "\n\n" + interviewFormat
	reply, err := m.generate(ctx, system, prompt.String(), photo)
	if err != nil {
		return interviewTurn{}, err
	}
	// 有的模型把分类标在口语开头。只朗读口语，整理内容和操作标记都留在后端。
	var turn interviewTurn
	if at := memoryMarker.FindStringSubmatchIndex(reply); at != nil {
		name := strings.TrimSpace(reply[at[2]:at[3]])
		body := strings.TrimSpace(reply[at[1]:])
		reply = strings.TrimSpace(reply[:at[0]])
		switch name {
		case "忆", "聊", "疑":
			turn.label = name
			if reply == "" {
				reply = body
			}
		default:
			turn.label = "忆"
			if name != "" && name != "原话" && len([]rune(name)) <= 24 && body != "" && len([]rune(body)) <= 300 && !strings.ContainsAny(body, "\r\n") && groundedDraft(line, body) {
				turn.topic, turn.summary = name, body
			}
		}
	}
	reply, _, _ = strings.Cut(reply, "\n")
	if reply == "" {
		return interviewTurn{}, errors.New("没有收到聊天回复")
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
		case turn.label == "忆" || past:
			reply = "那会儿，哪件小事您记得最清楚？"
			if strings.Contains(history, "阿禾　"+reply) {
				reply = "后来又发生了什么呀？"
			}
		default:
			reply = "嗯，咱们接着聊。"
		}
	}
	turn.reply = reply
	return turn, nil
}
