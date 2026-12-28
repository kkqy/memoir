package main

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const withdrawWords = `(?:不对[，,。 ]*)?我?(?:(?:刚才|刚刚|方才)我?)?(?:(?:这|那|上一)句)?(?:说错了|记错了|说岔了|记岔了|打错了|口误了?)`

var (
	pastHint     = regexp.MustCompile(`小时候|小时侯|那时候|那会儿|我那年|当年|从前|以前|过去我|我过去|我记得|还记得|后来|那一?年|那晚|那天|头一回|第一次|上小学|上中学|上大学|念大学|读大学|参加工作|进厂|下乡|插队|结婚那|刚毕业|出生|生于|我家原来|[0-9]{2,4}年|[0-9]+岁时`)
	todayHint    = regexp.MustCompile(`今天|今早|今儿|刚刚|刚才|这会儿|这两天|明天|明早|[上下]午好|早上好|晚上好|中午好|刚[去买送吃回到]`)
	omitHint     = regexp.MustCompile(`这(?:段|件事|事|个|些).{0,5}(?:别|不要|不想|不能)(?:写|记|提|放进|收录|告诉)|别写进|别记下来|不放进书里|只聊聊|替我保密`)
	quotedSpeech = regexp.MustCompile(`“[^”]*”|「[^」]*」|"[^"]*"`)
	omitPrevious = regexp.MustCompile(`^(?:` + withdrawWords + `[，,。！! ]*)?(?:(?:刚才|刚刚|方才)(?:说的)?)?(?:` +
		`(?:这|那|上一)(?:段话?|个|件事|条|句|事)(?:就|先)?(?:不要|不想|不|别)(?:写|记|提|收录|放进)(?:进书里?|到书里?|书里?|了)?|` +
		`先?(?:不要|别|不)(?:(?:写|记)(?:这|那|上一)(?:段话?|件事|条|句|事)|写进书里?|写到书里?|记下来|放进书里?|写了))[吧啊。！!]*$`)
	correctionHint = regexp.MustCompile(`说错了|记错了|记岔|说岔|听岔|听错了|打错了|口误|更正一下|应该是|不是.{1,18}[，,]?是`)
	retractLast    = regexp.MustCompile(`^` + withdrawWords + `[。！! ]*$`)
	correctionLead = regexp.MustCompile(`^` + withdrawWords + `[，,。！! ]*`)
	correctionEnd  = regexp.MustCompile(`[，,。 ]+` + withdrawWords + `[。！! ]*$`)
	notRecalled    = regexp.MustCompile(`想不起来|想不起了|想不清|记不清|记不得|不确定|不记得`)
	changeDetail   = regexp.MustCompile(`不是([^，,。！!？?]{1,16}?)[，, ]*(?:而是|应该是|是)([^，,。！!？?]{1,16})[。！!]*$`)
	yearsInSpeech  = regexp.MustCompile(`(?:[0-9０-９一二两三四五六七八九〇零○]{2,4}|阿[一二三四五六七八九])[\s　]*年`)
	ageInSpeech    = regexp.MustCompile(`[0-9０-９一二两三四五六七八九十百〇零○]+[\s　]*岁`)
	dateInSpeech   = regexp.MustCompile(`[0-9０-９一二三四五六七八九十]+[\s　]*月[\s　]*[0-9０-９一二三四五六七八九十]+[\s　]*[日号]`)
	bareYear       = regexp.MustCompile(`^(?:是|应该是)?[\s　]*([0-9０-９一二三四五六七八九〇零○]{4})[。！! ]*$`)
	elaboration    = regexp.MustCompile(`^(?:是的|是啊|对的|对|没错|确实|当时|那是|其实|那时候)[，,。 ]*`)
	timeAtStart    = regexp.MustCompile(`^(?:我?[0-9０-９一二两三四五六七八九十〇零○]+岁(?:那年|的?时候|时)|[0-9０-９一二两三四五六七八九〇零○]{4}年)`)
)

var (
	yearBeforeMe  = regexp.MustCompile(`^([0-9]{4}年)我`)
	schoolPhrase  = regexp.MustCompile(`[读念上]了?的?(小学|初中|中学|高中|大学)`)
	restatedYear  = regexp.MustCompile(`^(?:肯定是)?([0-9]{2,4}年)$`)
	simplifyClaim = strings.NewReplacer("我记得很清楚", "", "我记得", "", "我没记错", "", "真的是", "", "真的", "", "确实是", "", "确实", "", "没错", "", "那时候", "", "我是在", "我", "我在", "我", "当时", "", "就是", "", "就", "", "已经", "", "了", "", "的", "")
)

func casualToday(text string) bool {
	return todayHint.MatchString(text) && !pastHint.MatchString(normalizeNumbers(text))
}

func privateLine(text string) bool {
	return omitHint.MatchString(quotedSpeech.ReplaceAllString(text, "")) || strings.Contains(interviewCommand(text), "略过") || omitPrevious.MatchString(text)
}

// 只比较具体说法，保留数字和关系。相同的地方、不同的年份不能合并。
func claimWords(text string) string {
	text = normalizeNumbers(text)
	text = strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) {
			return -1
		}
		return r
	}, text)
	text = strings.TrimPrefix(strings.TrimPrefix(simplifyClaim.Replace(text), "对"), "是")
	text = yearBeforeMe.ReplaceAllString(text, "我$1")
	return schoolPhrase.ReplaceAllString(text, "上$1")
}

func sameClaim(left, right string) bool {
	a, b := claimWords(left), claimWords(right)
	return a != "" && a == b
}

func restatedEvent(text string) bool {
	text = normalizeNumbers(text)
	location := strings.TrimPrefix(strings.TrimPrefix(text, "我"), "是")
	return !notRecalled.MatchString(text) && (pastHint.MatchString(text) || pastEvent.MatchString(text) ||
		strings.HasPrefix(location, "在"))
}

// 只说时间时保留原句。重新讲了一件事时，整句采用本人的新说法，不能把新年份配上旧城市。
func amendedClaim(old, answer string) (corrected string, ambiguous bool) {
	parts := []*regexp.Regexp{dateInSpeech, ageInSpeech, yearsInSpeech}
	if detail := changeDetail.FindStringSubmatch(answer); detail != nil {
		from, to := strings.TrimSpace(detail[1]), strings.TrimSpace(detail[2])
		// 转写和打字常用不同的数字写法。只换完整的时间，不能把“八岁”替换到“十八岁”里。
		if year := bareYear.FindStringSubmatch(from); year != nil {
			from = year[1] + "年"
		}
		if year := bareYear.FindStringSubmatch(to); year != nil {
			to = year[1] + "年"
		}
		for _, part := range parts {
			if from == "" || part.FindString(from) != from {
				continue
			}
			var match []int
			for _, at := range part.FindAllStringIndex(old, -1) {
				if normalizeNumbers(old[at[0]:at[1]]) == normalizeNumbers(from) {
					if match != nil {
						return "", true
					}
					match = at
				}
			}
			if match == nil {
				return "", false
			}
			if part.FindString(to) != to {
				if restatedEvent(to) {
					return to + "。", false
				}
				return "", true
			}
			return old[:match[0]] + to + old[match[1]:], false
		}
		n := strings.Count(old, from)
		if n == 1 {
			if restatedEvent(to) && !restatedEvent(from) {
				return to + "。", false
			}
			return strings.Replace(old, from, to, 1), false
		}
		return "", n > 1
	}
	restated := correctionLead.ReplaceAllString(answer, "")
	restated = correctionEnd.ReplaceAllString(restated, "")
	restated = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(restated, "应该是"), "是"))
	next := strings.TrimRight(restated, "，,。！! ")
	if year := bareYear.FindStringSubmatch(next); year != nil {
		next = year[1] + "年"
	}
	for _, part := range parts {
		if next == "" || part.FindString(next) != next {
			continue
		}
		candidates := part.FindAllString(old, 2)
		if len(candidates) > 1 {
			return "", true
		}
		if len(candidates) == 1 && normalizeNumbers(next) != normalizeNumbers(candidates[0]) {
			return part.ReplaceAllString(old, next), false
		}
		return "", false
	}
	if (correctionLead.MatchString(answer) || correctionEnd.MatchString(answer)) && restatedEvent(restated) {
		return restated, false
	}
	return "", false
}

// 新消息先留下可核对的原文。即便没有文字模型，也能记下清楚的过去经历并搁置明显的时间错误。
func observe(ctx context.Context, tx pgx.Tx, bid, id int64, text string, editing bool) error {
	if editing {
		if err := forgetSummary(ctx, tx, bid, id); err != nil {
			return err
		}
	}
	if text == "" || privateLine(text) || interviewCommand(text) != "" {
		if !editing && omitPrevious.MatchString(text) {
			var previous int64
			err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM entries WHERE book_id=$1 AND id<$2
				AND kind<>'question' ORDER BY id DESC LIMIT 1),0)`, bid, id).Scan(&previous)
			if err != nil {
				return err
			}
			if previous != 0 {
				if err = omitMemory(ctx, tx, bid, previous); err != nil {
					return err
				}
			}
		}
		if editing || privateLine(text) {
			return omitMemory(ctx, tx, bid, id)
		}
		return nil
	}
	birth, err := knownBirth(ctx, tx, bid, id)
	if err != nil {
		return err
	}
	now := time.Now().Year()
	c := inspectChronology(text, now, birth)
	state := "recorded"
	var related int64
	var oldBirth int
	if editing {
		var oldState string
		err = tx.QueryRow(ctx, `SELECT COALESCE(m.birth_year,0),COALESCE(m.state,'') FROM entries e
			LEFT JOIN memories m ON m.source=e.id WHERE e.id=$1`, id).Scan(&oldBirth, &oldState)
		if err != nil {
			return err
		}
		if oldState == "excluded" || oldState == "replaced" {
			return nil
		}
	} else {
		var previous, lastSource int64
		err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT clarifies FROM entries
			WHERE book_id=$1 AND id<$2 ORDER BY id DESC LIMIT 1),0),
			COALESCE((SELECT id FROM entries WHERE book_id=$1 AND id<$2 AND kind<>'question' ORDER BY id DESC LIMIT 1),0)`, bid, id).Scan(&previous, &lastSource)
		if err != nil {
			return err
		}
		// “我刚才说错了”还没有给出正确说法。只搁置紧挨着的那件事，等本人补充。
		unsure := correctionLead.MatchString(text) && notRecalled.MatchString(text)
		if retractLast.MatchString(text) || unsure {
			_, err = tx.Exec(ctx, `WITH held AS (
				UPDATE memories SET state='pending',concern='本人说刚才讲错了'
				WHERE book_id=$1 AND state IN ('recorded','confirmed')
				AND source=COALESCE((SELECT related FROM memories WHERE source=$2 AND state='repeat'),$2)
				RETURNING book_id,source
			) INSERT INTO memories(source,book_id,body,state,related)
				SELECT $3,book_id,$4,'repeat',source FROM held WHERE NOT $5`, bid, lastSource, id, text, unsure)
			return err
		}
		correcting := correctionHint.MatchString(text)
		rows, err := tx.Query(ctx, `SELECT m.source,CASE WHEN e.selected THEN COALESCE(e.excerpt,m.body) ELSE m.body END,
			m.state,m.birth_year,m.concern FROM memories m JOIN entries e ON e.id=m.source
			WHERE m.book_id=$1 AND m.source<$2 AND m.state IN ('recorded','confirmed','pending')
			ORDER BY (m.source=$3) DESC,m.source DESC LIMIT 60`, bid, id, previous)
		if err != nil {
			return err
		}
		type candidate struct {
			ID          int64
			Text, State string
			Birth       int
			Concern     string
		}
		recent, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
		if err != nil {
			return err
		}
		for i, old := range recent {
			asked := old.ID == previous && old.State == "pending"
			if asked && old.Concern == "两次提到的出生年份不同" && c.Year == old.Birth && len([]rune(text)) <= 14 {
				text = old.Text
				c = inspectChronology(text, now, 0)
				state, related, oldBirth = "confirmed", old.ID, old.Birth
				break
			}
			if asked && isAffirmative(text) {
				// 对少见经历的明确答复有效。无法成立的日历和先后顺序仍需改正。
				if old.Concern == "需要再听本人说清楚" && inspectChronology(old.Text, now, birth).Concern == "" {
					_, err = tx.Exec(ctx, `UPDATE memories SET state='confirmed',concern='' WHERE source=$1`, old.ID)
					return err
				}
				return nil
			}
			// 请本人分开讲后，新说的那一件单独记。另一件仍要等本人核对。
			if asked && old.Concern == "需要分清更正的是哪一处" && !correcting {
				if restatedYear.MatchString(claimWords(text)) || bareYear.MatchString(text) {
					state, related = "repeat", old.ID
					break
				}
				continue
			}
			if asked || (i == 0 && correcting && (lastSource == old.ID || changeDetail.MatchString(text))) {
				fixed, ambiguous := amendedClaim(old.Text, text)
				if ambiguous || fixed == "" && lastSource == old.ID && correctionLead.MatchString(text) {
					// 本人已经否定上一句，但没说清要改哪一处。原话和改口都只留在聊天里。
					concern := "本人说刚才讲错了"
					if ambiguous {
						concern = "需要分清更正的是哪一处"
					}
					_, err = tx.Exec(ctx, `UPDATE memories SET state='pending',concern=$2 WHERE source=$1`, old.ID, concern)
					if err != nil {
						return err
					}
					state, related = "repeat", old.ID
					break
				}
				if asked && old.Concern == "需要再听本人说清楚" && fixed == "" && elaboration.MatchString(text) {
					// 比如“三岁当校长”经澄清是学校演出。保留本人解释，不沿用字面结论。
					explanation := elaboration.ReplaceAllString(text, "")
					if len([]rune(explanation)) >= 5 {
						fixed = explanation
						if when := timeAtStart.FindString(old.Text); when != "" && !timeAtStart.MatchString(fixed) {
							fixed = when + "，" + fixed
						}
					}
				}
				retelling := asked && old.Concern == "本人说刚才讲错了"
				if retelling && fixed == "" && restatedEvent(text) && !correcting && !casualToday(text) {
					fixed = text
				}
				if fixed != "" && (correcting || retelling || len([]rune(text)) <= 13 || old.Concern == "需要再听本人说清楚") {
					text, c = fixed, inspectChronology(fixed, now, birth)
					state, related, oldBirth = "confirmed", old.ID, old.Birth
					break
				}
			}
			if i == 0 && old.State == "pending" && lastSource == old.ID {
				repeated := restatedYear.FindStringSubmatch(claimWords(text))
				if isAffirmative(text) || repeated != nil && strings.Contains(claimWords(old.Text), repeated[1]) {
					state, related = "repeat", old.ID
					break
				}
			}
			if sameClaim(old.Text, text) || (old.State == "pending" && old.Birth != 0 && old.Birth == c.BirthYear) {
				state, related = "repeat", old.ID
				break
			}
		}
	}
	// 新说法也可能有疑点。无论能否直接入稿，都不能再用已经否定的旧说法。
	if state == "confirmed" {
		_, err = tx.Exec(ctx, `WITH previous AS (UPDATE memories SET state='replaced' WHERE source=$1 RETURNING source)
			UPDATE entries SET selected=false WHERE id IN (SELECT source FROM previous)`, related)
		if err != nil {
			return err
		}
	}
	if state != "repeat" {
		switch {
		case c.Concern != "":
			state = "pending"
		case state != "confirmed" && (!pastHint.MatchString(normalizeNumbers(text)) || nonliteral.MatchString(text)) && c.BirthYear == 0:
			if !editing {
				return nil
			}
			var existed bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM memories WHERE source=$1)", id).Scan(&existed); err != nil {
				return err
			}
			if !existed {
				return nil
			}
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO memories(source,book_id,body,event_year,birth_year,state,concern,related)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,0))
		ON CONFLICT (source) DO UPDATE SET body=excluded.body,event_year=excluded.event_year,
		birth_year=excluded.birth_year,state=excluded.state,concern=excluded.concern,related=excluded.related`,
		id, bid, text, c.Year, c.BirthYear, state, c.Concern, related)
	if err != nil {
		return err
	}
	if oldBirth > 0 || c.BirthYear > 0 && state != "repeat" {
		verified := 0
		if state == "confirmed" || (editing && state == "recorded") {
			verified = c.BirthYear
		}
		return reviewDates(ctx, tx, bid, verified)
	}
	return nil
}

func isAffirmative(text string) bool {
	text = strings.NewReplacer("，", "", ",", "", " ", "").Replace(text)
	switch strings.Trim(strings.TrimSpace(text), "。，.！! ") {
	case "对", "对的", "是", "是的", "是啊", "没错", "对没错", "就是这样", "确实如此", "我确定", "我没记错", "没记错", "真的", "真的没错":
		return true
	}
	return false
}

func (s *server) add(ctx context.Context, bid int64, kind, text string, photo []byte) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO entries(book_id,kind,body,photo) VALUES ($1,$2,$3,$4) RETURNING id`, bid, kind, text, photo).Scan(&id)
		if err != nil || kind == "question" {
			return err
		}
		return observe(ctx, tx, bid, id, text, false)
	})
	return id, err
}
