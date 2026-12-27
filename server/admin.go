package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

//go:embed web/admin.html
var adminHTML string

var adminPage = template.Must(template.New("admin").Parse(adminHTML))

//go:embed web/join.html
var joinHTML string

var invitationPage = template.Must(adminPage.New("join").Parse(joinHTML))

func invitation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	invitationPage.Execute(w, nil)
}

type adminSessions struct {
	mu      sync.Mutex
	expires map[string]time.Time
}

const sessionCookie = "memoir_admin"

func (s *server) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	return s.sessions.expires[cookie.Value].After(time.Now())
}

func (s *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.signedIn(r) {
			http.Redirect(w, r, "/admin/", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	username, password := r.PostFormValue("username"), r.PostFormValue("password")
	if username != s.username || subtle.ConstantTimeCompare([]byte(password), []byte(s.password)) != 1 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		adminPage.Execute(w, adminData{Error: "用户名或密码不正确，请重新输入。"})
		return
	}
	key := rand.Text()
	now := time.Now()
	s.sessions.mu.Lock()
	if s.sessions.expires == nil {
		s.sessions.expires = map[string]time.Time{}
	}
	for token, expiry := range s.sessions.expires {
		if !expiry.After(now) {
			delete(s.sessions.expires, token)
		}
	}
	s.sessions.expires[key] = now.Add(12 * time.Hour)
	s.sessions.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: key, Path: "/admin/", HttpOnly: true,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.mu.Lock()
		delete(s.sessions.expires, cookie.Value)
		s.sessions.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/admin/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}

type narrator struct {
	ID     int64
	Alias  string
	Active bool
	Books  int
	Date   string
}

type adminData struct {
	LoggedIn                                      bool
	Username, Error, Code, Alias, Model, ASR, TTS string
	SampleLine, SampleNotes                       string
	People                                        []narrator
	Active, Books                                 int
	SettingsNotice                                string
	Settings                                      struct {
		Protocol, BaseURL, Model, SpeechURL, ASR, TTS, Voice string
		Silence                                              int
	}
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	s.renderAdmin(w, r, adminData{})
}

func (s *server) renderAdmin(w http.ResponseWriter, r *http.Request, d adminData) {
	w.Header().Set("Cache-Control", "no-store")
	d.LoggedIn = s.signedIn(r)
	if d.LoggedIn {
		d.Username = s.username
		c := s.currentServices()
		d.SettingsNotice = c.notice
		d.Settings.Protocol, d.Settings.BaseURL, d.Settings.Model = c.model.protocol, c.model.baseURL, c.model.name
		d.Settings.SpeechURL, d.Settings.ASR, d.Settings.Silence = c.voice.endpoint, c.voice.asr, c.voice.silence
		d.Settings.TTS, d.Settings.Voice = c.voice.tts, c.voice.voice
		if c.model.key != "" {
			d.Model = c.model.name
		}
		d.SampleLine, d.SampleNotes = rehearsalLine, rehearsalNotes
		if c.voice.key != "" {
			d.ASR = c.voice.asr
			if d.Model != "" {
				d.TTS = c.voice.tts
			}
		}
		rows, err := s.db.Query(r.Context(), `
			SELECT n.id, n.alias, n.active, count(b.id), to_char(n.created_at, 'YYYY.MM.DD')
			FROM narrators n LEFT JOIN books b ON b.narrator_id=n.id
			GROUP BY n.id ORDER BY n.id DESC`)
		if err != nil {
			internalError(w, err)
			return
		}
		d.People, err = pgx.CollectRows(rows, pgx.RowToStructByPos[narrator])
		if err != nil {
			internalError(w, err)
			return
		}
		for _, p := range d.People {
			if p.Active {
				d.Active++
			}
			d.Books += p.Books
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	adminPage.Execute(w, d)
}

func (s *server) createNarrator(w http.ResponseWriter, r *http.Request) {
	alias := strings.TrimSpace(r.PostFormValue("alias"))
	if alias == "" || utf8.RuneCountInString(alias) > 48 {
		s.renderAdmin(w, r, adminData{Error: "请填写 1 至 48 个字的称呼。"})
		return
	}
	code := rand.Text()
	hash := sha256.Sum256([]byte(code))
	_, err := s.db.Exec(r.Context(), "INSERT INTO narrators (alias,access_hash) VALUES ($1,$2)", alias, hash[:])
	if err != nil {
		internalError(w, err)
		return
	}
	s.renderAdmin(w, r, adminData{Code: code, Alias: alias})
}

func (s *server) changeAccess(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	action := r.PostFormValue("access")
	if err != nil || (action != "enable" && action != "disable") {
		http.Error(w, "请选择需要更改的讲述者。", http.StatusBadRequest)
		return
	}
	tag, err := s.db.Exec(r.Context(), "UPDATE narrators SET active=$1 WHERE id=$2", action == "enable", id)
	if err != nil {
		internalError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}
