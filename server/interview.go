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

const interviewer = `你叫阿禾，是一个陪人聊家常、听人讲往事的 AI。像坐在身边的老朋友，用“您”，不编自己的亲身经历。
先为对方最后的这句话选一个标记，接着写一句家常话。
【忆】提到自己或家人过去经历的事，哪怕只是一个小细节。顺着前文讲过去，也算。
【疑】仅限存在具体的明显矛盾，如年龄与经历、年代与事物明显冲突。少见的经历、合理的出生年份和单纯的省略句用【忆】。有疑点时先听，不附和也不追问。
【聊】日常闲聊、现在的习惯、提问、玩笑、假设、愿望等。
把对方当平等的朋友。说话短一点，语气平实。听清是谁做了什么，别把家人的事说成对方的。只回应实际听到的细节。原因、心情、人物关系，都留给对方自己讲。一次最多问一个问题，已经告诉您的事不用再问。
示例（与实际对话无关）
刚晾完衣服。 → 【聊】辛苦啦，歇会儿吧。
我平时爱喝绿茶。 → 【聊】您喜欢哪种绿茶呀？
小时候在河里洗衣裳。 → 【忆】那条河离家远吗？
不远，出了院门就是。 → 【忆】一出门就到河边了呀。
我哥跑得快，我追不上。 → 【忆】您哥哥跑得真快呀。
想改天再讲。 → 【聊】好呀，咱们哪天想起来再聊。`

// 讲述者可以在一句话的末尾直接控制访谈。语音转写有时没有标点。
// 消息原文保留在聊天里，要求略过的内容不再用于写稿。
func interviewCommand(text string) string {
	last := strings.TrimRight(strings.TrimSpace(text), "。！？…，,.!?")
	last = strings.TrimSuffix(last, "吧")
	switch {
	case last == "记不清了", last == "我记不清了", last == "想不起来了", last == "我想不起来了", last == "记不得了", last == "我也记不清了":
		return "没关系，咱们先放一放，想起来再说。"
	case strings.HasSuffix(last, "这事别写"), strings.HasSuffix(last, "这段别写"),
		strings.HasSuffix(last, "这段别问了"), strings.HasSuffix(last, "这段不要写进书里"):
		return "好，咱们略过这段。"
	case last == "换个话题", strings.HasSuffix(last, "咱们换个话题"), strings.HasSuffix(last, "我们换个话题"):
		return "好，换个话题。您想聊点什么？"
	case strings.HasSuffix(last, "不想讲以前的事了"), strings.HasSuffix(last, "不想聊过去了"), strings.HasSuffix(last, "先不说这个"), strings.HasSuffix(last, "不想聊这个了"):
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
	labelPrefix = regexp.MustCompile(`^[【\[]([忆疑聊])[】\]]\s*`)
	leading     = regexp.MustCompile(`肯定|一定很|想必|准是|是不是|看来|是怕|舍不得|是为了|是因为|是觉得|是专门|一定是|心里一定|一[夜宿]没睡|睡得真(?:香|安稳)`)
	greeting    = regexp.MustCompile(`^(早上好|早安|早啊|上午好|中午好|下午好|晚上好|您好|你好)`)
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
	if len(photo) > 0 {
		prompt.WriteString("只问一句“照片里这件……，有什么故事吗？”。填入图中看得清的一样东西。不加描述，不猜人物身份、关系、地点或年代。")
	} else {
		prompt.WriteString("讲过去或补充细节用【忆】，有明确常识矛盾才用【疑】。只回应一句，25字以内。不要自作主张补充天气、感受或动机。")
		lastTurn := strings.TrimSpace(history)
		// 对方刚回答过一个问题时，先接住这句话，尤其别把刚选过的两件事又问一遍。
		switch {
		case strings.HasSuffix(lastTurn, "？") || strings.HasSuffix(lastTurn, "?"):
			prompt.WriteString("上个问题有了答案。只用对方原话中的几个词来接话，一句陈述句。对方的“我”改成“您”，可以加个语气词。不添加新的人物、动作或解读。")
		case (b.Notes != "" || strings.Contains(history, "本人从前提到的往事")) && strings.ContainsAny(line, "回次接续讲聊"):
			prompt.WriteString("请先检查说的是哪件事。若同一地点有几次经历且没说清，先问“您想聊……那次，还是……那次？”，把两件事各自的目的填进去。若已明确，就只顺着当前这件事邀请对方多讲一点。")
		case pastHint.MatchString(normalizeNumbers(line)):
			prompt.WriteString("顺着刚提到的人或事，问一件对方还没讲到的小事。用“什么”“怎么”“哪儿”这样的问法，别让对方只回答是或否。")
		case strings.Count(history, "讲述者　") >= 2 && !pausedTopic.MatchString(history):
			prompt.WriteString("要是刚说到日常手艺或熟悉的地方，顺口问一问“这门手艺您最早跟谁学的呀？”或“那儿从前什么样啊？”，把手艺、地方换成对方刚才的说法。已经讲起往事就顺着听。其他情况只聊当下。")
		default:
			prompt.WriteString("像老朋友一样接话。聊家常时用陈述句，先不提问。")
		}
	}
	reply, err := m.generate(ctx, interviewer, prompt.String(), photo)
	if err != nil {
		return "", "", err
	}
	label := ""
	if match := labelPrefix.FindStringSubmatch(reply); match != nil {
		label = match[1]
		reply = strings.TrimSpace(reply[len(match[0]):])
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
		case strings.HasSuffix(strings.TrimSpace(history), "？"):
			reply = "嗯，您慢慢说，我听着呢。"
		case label == "忆" || pastHint.MatchString(normalizeNumbers(line)):
			reply = "那会儿，您还记得些什么呀？"
		default:
			reply = "嗯，咱们接着聊。"
		}
	}
	return reply, label, nil
}
