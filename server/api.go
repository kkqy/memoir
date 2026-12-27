package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type book struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Notes string `json:"notes"`
	Draft string `json:"draft"`
}

type entry struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Body     string `json:"body"`
	Original string `json:"original,omitempty"`
	Selected bool   `json:"selected"`
	Excerpt  string `json:"excerpt"`
	Eligible bool   `json:"eligible"`
}

// “是1973年”这样的改口在聊天里保留原样。摘录时优先采用本人选过的文字，其次采用核对后的完整往事。
const entryExcerpt = `COALESCE(excerpt,(SELECT m.body FROM memories m WHERE m.source=entries.id AND m.state='confirmed'),corrected,body)`

const entryColumns = `id,kind,COALESCE(corrected,body),
	CASE WHEN corrected IS NULL THEN '' ELSE body END,
	selected,` + entryExcerpt + `,kind<>'question'
	AND NOT EXISTS(SELECT 1 FROM memories m WHERE m.source=entries.id AND m.state NOT IN ('recorded','confirmed'))`

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, message string) {
	send(w, status, map[string]string{"error": message})
}

func internalError(w http.ResponseWriter, err error) {
	log.Printf("处理请求失败，%T", err)
	problem(w, http.StatusInternalServerError, "这次操作没有完成，请稍后再试。")
}

func receive(w http.ResponseWriter, r *http.Request, dest any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := json.NewDecoder(r.Body).Decode(dest); err != nil {
		problem(w, http.StatusBadRequest, "内容无法读取，请检查内容或选择更小的照片。")
		return false
	}
	return true
}

func (s *server) member(next func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			problem(w, 401, "请先输入试访码。")
			return
		}
		hash := sha256.Sum256([]byte(token))
		var id int64
		err := s.db.QueryRow(r.Context(), "SELECT id FROM narrators WHERE access_hash=$1 AND active", hash[:]).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			problem(w, 401, "试访码无效或已暂停。")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}
		next(w, r, id)
	}
}

func (s *server) book(next func(http.ResponseWriter, *http.Request, book)) http.HandlerFunc {
	return s.member(func(w http.ResponseWriter, r *http.Request, owner int64) {
		id, err := strconv.ParseInt(r.PathValue("book"), 10, 64)
		if err != nil {
			problem(w, 404, "找不到这本书。")
			return
		}
		var b book
		err = s.db.QueryRow(r.Context(), "SELECT id,title,notes,draft FROM books WHERE id=$1 AND narrator_id=$2", id, owner).Scan(&b.ID, &b.Title, &b.Notes, &b.Draft)
		if errors.Is(err, pgx.ErrNoRows) {
			problem(w, 404, "找不到这本书。")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}
		next(w, r, b)
	})
}

func (s *server) listBooks(w http.ResponseWriter, r *http.Request, owner int64) {
	type summary struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Entries int    `json:"entries"`
	}
	rows, err := s.db.Query(r.Context(), `SELECT b.id,b.title,count(e.id) FILTER (WHERE e.kind<>'question')
		FROM books b LEFT JOIN entries e ON e.book_id=b.id
		WHERE b.narrator_id=$1 GROUP BY b.id ORDER BY GREATEST(b.created_at, MAX(e.created_at)) DESC,b.id DESC`, owner)
	if err != nil {
		internalError(w, err)
		return
	}
	books, err := pgx.CollectRows(rows, pgx.RowToStructByPos[summary])
	if err != nil {
		internalError(w, err)
		return
	}
	result := s.currentServices().capabilities()
	result["books"] = books
	result["watch_services"] = true
	send(w, 200, result)
}

func (s *server) newBook(w http.ResponseWriter, r *http.Request, owner int64) {
	var in struct{ Title string }
	if !receive(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		in.Title = "我的回忆录"
	}
	if utf8.RuneCountInString(in.Title) > 100 {
		problem(w, 400, "书名需要 1 至 100 个字。")
		return
	}
	b := book{Title: in.Title}
	err := s.db.QueryRow(r.Context(), "INSERT INTO books (narrator_id,title) VALUES ($1,$2) RETURNING id", owner, in.Title).Scan(&b.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	send(w, 201, b)
}

func (s *server) showBook(w http.ResponseWriter, r *http.Request, b book) {
	rows, err := s.db.Query(r.Context(), "SELECT "+entryColumns+" FROM entries WHERE book_id=$1 ORDER BY id", b.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
	if err != nil {
		internalError(w, err)
		return
	}
	memories, err := s.timeline(r.Context(), b.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	send(w, 200, map[string]any{"book": b, "entries": entries, "memories": memories})
}

func (s *server) editBook(w http.ResponseWriter, r *http.Request, b book) {
	var update struct{ Title, Notes, Draft *string }
	if !receive(w, r, &update) {
		return
	}
	if update.Title != nil {
		*update.Title = strings.TrimSpace(*update.Title)
		if *update.Title == "" || utf8.RuneCountInString(*update.Title) > 100 {
			problem(w, 400, "书名需要 1 至 100 个字。")
			return
		}
	}
	err := s.db.QueryRow(r.Context(), `UPDATE books SET notes=COALESCE($1,notes),draft=COALESCE($2,draft),title=COALESCE($3,title)
		WHERE id=$4 RETURNING notes,draft,title`, update.Notes, update.Draft, update.Title, b.ID).Scan(&b.Notes, &b.Draft, &b.Title)
	if err != nil {
		internalError(w, err)
		return
	}
	send(w, 200, b)
}

func (s *server) addEntry(w http.ResponseWriter, r *http.Request, b book) {
	var in struct {
		Body  string
		Photo []byte
		Voice bool
	}
	if !receive(w, r, &in) {
		return
	}
	body := strings.TrimSpace(in.Body)
	kind := "text"
	switch {
	case in.Photo != nil:
		mime := http.DetectContentType(in.Photo)
		if mime != "image/jpeg" && mime != "image/png" {
			problem(w, 400, "请选择 JPG 或 PNG 照片。")
			return
		}
		kind = "photo"
	case body == "":
		problem(w, 400, "先写几句话，或选一张照片。")
		return
	case in.Voice:
		kind = "voice"
	}
	if utf8.RuneCountInString(body) > 20000 {
		problem(w, 400, "请将这段往事分几次发送。")
		return
	}
	id, err := s.add(r.Context(), b.ID, kind, body, in.Photo)
	if err != nil {
		internalError(w, err)
		return
	}
	result := map[string]any{"id": id}
	if model := s.currentServices().model; model.key != "" {
		question, err := s.ask(r.Context(), b, id, in.Photo, model)
		if err == nil {
			err = s.keepReply(r.Context(), b.ID, question)
		}
		if err != nil {
			result["notice"] = "您的话已保存。阿禾暂时没能回复。"
		}
	}
	send(w, 201, result)
}

func (s *server) selectEntry(w http.ResponseWriter, r *http.Request, b book) {
	var in struct {
		Selected *bool
		Excerpt  *string
	}
	if !receive(w, r, &in) {
		return
	}
	if in.Selected == nil {
		problem(w, 400, "请选择是否用于成书。")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, 404, "找不到这段讲述。")
		return
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if !*in.Selected {
			return omitMemory(ctx, tx, b.ID, id)
		}
		var excerpt string
		err := tx.QueryRow(ctx, `UPDATE entries SET selected=true,excerpt=COALESCE($3,`+entryExcerpt+`)
			WHERE book_id=$1 AND id=$2 AND kind<>'question' RETURNING excerpt`, b.ID, id, in.Excerpt).Scan(&excerpt)
		if err != nil {
			return err
		}
		if privateLine(excerpt) {
			return omitMemory(ctx, tx, b.ID, id)
		}
		if excerpt == "" {
			// 没有图注的照片也可以再次选入，不产生一条空白往事。
			_, err = tx.Exec(ctx, `DELETE FROM memories WHERE source=$1 AND state='excluded'
				AND EXISTS (SELECT 1 FROM entries WHERE id=$1 AND kind='photo')`, id)
			return err
		}
		// 只有本人重新选入才撤销“不写”，之后只采用选中的这部分。
		tag, err := tx.Exec(ctx, `UPDATE memories SET state='recorded',body=$2 WHERE source=$1 AND state='excluded'`, id, excerpt)
		if err == nil && tag.RowsAffected() == 1 {
			return observe(ctx, tx, b.ID, id, excerpt, true)
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, 404, "找不到这段讲述。")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) correctTranscript(w http.ResponseWriter, r *http.Request, b book) {
	var in struct{ Text string }
	if !receive(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > 20000 {
		problem(w, 400, "请保留 1 至 20000 个字的讲述。")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, 404, "找不到这条消息。")
		return
	}
	var e entry
	// 已选但未另写摘录的旧记录，沿用选入当时的原话。
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE entries SET corrected=NULLIF($3,body),
			excerpt=CASE
			WHEN selected AND COALESCE(excerpt,corrected,body)=COALESCE(corrected,body)
				AND EXISTS(SELECT 1 FROM memories WHERE source=$2 AND state='pending') THEN $3
			WHEN selected THEN COALESCE(excerpt,corrected,body) ELSE excerpt END
			WHERE book_id=$1 AND id=$2 AND kind IN ('text','voice')`, b.ID, id, in.Text)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if err = observe(ctx, tx, b.ID, id, in.Text, true); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT "+entryColumns+" FROM entries WHERE id=$1", id).
			Scan(&e.ID, &e.Kind, &e.Body, &e.Original, &e.Selected, &e.Excerpt, &e.Eligible)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, 404, "找不到这条消息。")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	send(w, 200, e)
}

func (s *server) photo(w http.ResponseWriter, r *http.Request, b book) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var raw []byte
	err = s.db.QueryRow(r.Context(), "SELECT photo FROM entries WHERE id=$1 AND book_id=$2 AND kind='photo'", id, b.ID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(raw))
	w.Write(raw)
}
