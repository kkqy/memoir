package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// 每条往事都能找到讲述它的那条消息。正文只来自本人原话或本人的手动修正。
type memory struct {
	ID          int64  `json:"id"`
	Source      int64  `json:"source"`
	Text        string `json:"text"`
	State       string `json:"state"`
	Year        int    `json:"year,omitempty"`
	Birth       int    `json:"-"`
	Concern     string `json:"-"`
	Summary     string `json:"-"`
	Topic       string `json:"-"`
	TopicSource int64  `json:"-"`
}

func (s *server) timeline(ctx context.Context, bid int64) ([]memory, error) {
	rows, err := s.db.Query(ctx, `SELECT m.source,m.source,
		CASE WHEN e.selected THEN COALESCE(e.excerpt,m.body) ELSE m.body END,
		m.state,m.event_year,m.birth_year,m.concern,m.summary,m.topic,COALESCE(m.topic_source,0)
		FROM memories m JOIN entries e ON e.id=m.source WHERE m.book_id=$1 AND m.state IN ('recorded','pending','confirmed')
		ORDER BY NULLIF(m.event_year,0),m.source`, bid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[memory])
}

// 原话被本人改写后，不能再拿改写前的摘要续聊。其余往事各自保留。
func forgetSummary(ctx context.Context, tx pgx.Tx, bid, id int64) error {
	_, err := tx.Exec(ctx, `WITH reviewed AS (UPDATE books SET last_review=now() WHERE id=$1)
		UPDATE memories SET summary='',topic='',topic_source=NULL WHERE book_id=$1 AND source=$2`, bid, id)
	return err
}

// 聊天里说“别写”、长按原话和在往事里移出，三处都要同时取消摘录。
func omitMemory(ctx context.Context, tx pgx.Tx, bid, id int64) error {
	tag, err := tx.Exec(ctx, `WITH reviewed AS (UPDATE books SET last_review=now() WHERE id=$1), omitted AS (
		UPDATE entries SET selected=false WHERE book_id=$1 AND kind<>'question'
		AND (id=$2 OR id=(SELECT related FROM memories WHERE source=$2 AND book_id=$1 AND state='repeat'))
		RETURNING id,book_id,COALESCE(corrected,body) AS body
	) INSERT INTO memories(source,book_id,body,state) SELECT id,book_id,body,'excluded' FROM omitted
		ON CONFLICT (source) DO UPDATE SET state='excluded',summary='',topic='',topic_source=NULL`, bid, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return reviewDates(ctx, tx, bid, 0)
}

func knownBirth(ctx context.Context, tx pgx.Tx, bid, except int64) (int, error) {
	var year int
	err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT birth_year FROM memories WHERE book_id=$1
		AND source<>$2 AND state IN ('recorded','confirmed') AND birth_year>0
		ORDER BY source DESC LIMIT 1),0)`, bid, except).Scan(&year)
	return year, err
}

// 出生年份有时在讲过其他往事后才提到。对可以确定先后关系的旧说法重新核对。
func reviewDates(ctx context.Context, tx pgx.Tx, bid int64, verified int) error {
	// 两个都说得通的出生年份也可能互相矛盾。先一并搁置，等本人明确选定。
	if verified > 0 {
		_, err := tx.Exec(ctx, `UPDATE memories SET state='replaced' WHERE book_id=$1 AND birth_year>0
			AND (state IN ('recorded','confirmed') AND birth_year<>$2
				OR state='pending' AND concern='两次提到的出生年份不同')`, bid, verified)
		if err != nil {
			return err
		}
	} else {
		var count int
		err := tx.QueryRow(ctx, `SELECT COUNT(DISTINCT birth_year) FROM memories WHERE book_id=$1 AND birth_year>0
			AND (state IN ('recorded','confirmed') OR state='pending' AND concern='两次提到的出生年份不同')`, bid).Scan(&count)
		if err != nil {
			return err
		}
		if count > 1 {
			_, err = tx.Exec(ctx, `UPDATE memories SET state='pending',concern='两次提到的出生年份不同'
				WHERE book_id=$1 AND birth_year>0 AND state IN ('recorded','confirmed')`, bid)
			return err
		}
	}
	birth, err := knownBirth(ctx, tx, bid, 0)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT source,body,concern FROM memories
		WHERE book_id=$1 AND birth_year=0 AND (state IN ('recorded','confirmed') OR
		(state='pending' AND concern IN ($2,'讲述中的上学或工作时间早于出生年份','年龄和出生年份对不上')))`, bid, beforeBirth)
	if err != nil {
		return err
	}
	type earlier struct {
		Source        int64
		Text, Concern string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[earlier])
	if err != nil {
		return err
	}
	for _, old := range list {
		c := inspectChronology(old.Text, time.Now().Year(), birth)
		if old.Concern == c.Concern {
			continue
		}
		_, err = tx.Exec(ctx, `UPDATE memories SET concern=$1,state=CASE WHEN $1<>'' THEN 'pending'
			WHEN state='pending' THEN 'recorded' ELSE state END
			WHERE source=$2`, c.Concern, old.Source)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *server) editMemory(w http.ResponseWriter, r *http.Request, b book) {
	var in struct{ Action, Text string }
	if !receive(w, r, &in) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, 404, "没有找到这段往事。")
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Action == "correct" && (in.Text == "" || utf8.RuneCountInString(in.Text) > 20000) {
		problem(w, 400, "请写下您记得的说法。")
		return
	}
	if in.Action != "correct" && in.Action != "confirm" && in.Action != "exclude" {
		problem(w, 400, "请选择修改、确认或移出。")
		return
	}
	ctx := r.Context()
	var concern string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var text string
		var oldBirth int
		if err := tx.QueryRow(ctx, `SELECT body,birth_year FROM memories WHERE book_id=$1 AND source=$2
			AND state IN ('recorded','confirmed','pending')`, b.ID, id).Scan(&text, &oldBirth); err != nil {
			return err
		}
		if in.Action == "exclude" {
			return omitMemory(ctx, tx, b.ID, id)
		}
		if in.Action == "correct" {
			text = in.Text
		}
		birth, err := knownBirth(ctx, tx, b.ID, id)
		if err != nil {
			return err
		}
		c := inspectChronology(text, time.Now().Year(), birth)
		if c.Concern != "" {
			concern = c.Concern
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE memories SET body=$2,state='confirmed',concern='',event_year=$3,birth_year=$4
			WHERE source=$1`, id, text, c.Year, c.BirthYear); err != nil {
			return err
		}
		if in.Action == "correct" {
			if err = forgetSummary(ctx, tx, b.ID, id); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE entries SET excerpt=$2 WHERE id=$1 AND selected`, id, text); err != nil {
				return err
			}
		}
		if c.BirthYear != 0 || oldBirth != 0 {
			return reviewDates(ctx, tx, b.ID, c.BirthYear)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, 404, "没有找到这段往事。")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if concern != "" {
		problem(w, 400, concern+"。可以改一下，记不清的地方也可以先留空。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
