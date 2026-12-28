package main

import (
	"context"
	"net/http"
	"time"
)

type progressCounts struct {
	Texts, Voices, Photos, Replies int
	Recent, Selected               int
	Stories, Confirmed, Pending    int
	Paragraphs, Summarized         int
	Drafts, Characters             int
	Last                           *time.Time
}

func (p progressCounts) Materials() int { return p.Texts + p.Voices + p.Photos }
func (p progressCounts) Messages() int  { return p.Materials() + p.Replies }

func (p *progressCounts) add(b progressCounts) {
	p.Texts += b.Texts
	p.Voices += b.Voices
	p.Photos += b.Photos
	p.Replies += b.Replies
	p.Recent += b.Recent
	p.Selected += b.Selected
	p.Stories += b.Stories
	p.Paragraphs += b.Paragraphs
	p.Summarized += b.Summarized
	p.Confirmed += b.Confirmed
	p.Pending += b.Pending
	p.Drafts += b.Drafts
	p.Characters += b.Characters
	if b.Last != nil && (p.Last == nil || b.Last.After(*p.Last)) {
		p.Last = b.Last
	}
}

type narrator struct {
	ID     int64
	Alias  string
	Active bool
	Joined time.Time
	Total  progressCounts
}

type adminProgress struct {
	People []narrator
	Active int
	Total  progressCounts
}

func (d adminProgress) Paused() int { return len(d.People) - d.Active }

// 一段记忆可以来自多条讲述。只统计条数和段数，不读取原文和整理后的正文。
func (s *server) loadProgress(ctx context.Context, d *adminProgress) error {
	rows, err := s.db.Query(ctx, `
		SELECT n.id, n.alias, n.active, n.created_at,
			count(*) FILTER (WHERE e.kind='text'),
			count(*) FILTER (WHERE e.kind='voice'),
			count(*) FILTER (WHERE e.kind='photo'),
			count(*) FILTER (WHERE e.kind='question'),
			count(*) FILTER (WHERE e.kind<>'question' AND e.created_at >= now() - interval '168 hours'),
			count(*) FILTER (WHERE e.selected AND (m.source IS NULL OR m.state IN ('recorded','confirmed'))),
			count(*) FILTER (WHERE m.state IN ('recorded','confirmed')),
			count(*) FILTER (WHERE m.state='confirmed'),
			count(*) FILTER (WHERE m.state='pending'),
			count(DISTINCT coalesce(origin.source,m.source)) FILTER (WHERE m.state IN ('recorded','confirmed')),
			count(*) FILTER (WHERE m.state IN ('recorded','confirmed') AND m.summary<>''
				AND (m.topic<>'' OR origin.source IS NOT NULL)),
			char_length(regexp_replace(coalesce(b.draft,''), '[[:space:]　]+', '', 'g')),
			max(e.created_at) FILTER (WHERE e.kind<>'question')
		FROM narrators n
		JOIN books b ON b.narrator_id=n.id
		LEFT JOIN entries e ON e.book_id=b.id
		LEFT JOIN memories m ON m.source=e.id
		LEFT JOIN memories origin ON origin.source=m.topic_source AND origin.book_id=b.id
			AND origin.state IN ('recorded','confirmed') AND origin.topic<>''
		GROUP BY n.id,b.id ORDER BY n.id DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n narrator
		p := &n.Total
		if err := rows.Scan(&n.ID, &n.Alias, &n.Active, &n.Joined,
			&p.Texts, &p.Voices, &p.Photos, &p.Replies, &p.Recent, &p.Selected,
			&p.Stories, &p.Confirmed, &p.Pending, &p.Paragraphs, &p.Summarized, &p.Characters, &p.Last); err != nil {
			return err
		}
		if n.Active {
			d.Active++
		}
		if p.Characters > 0 {
			p.Drafts = 1
		}
		d.People = append(d.People, n)
		d.Total.add(n.Total)
	}
	return rows.Err()
}

func (s *server) refreshProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var d adminProgress
	if err := s.loadProgress(r.Context(), &d); err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	progressPage.Execute(w, d)
}
