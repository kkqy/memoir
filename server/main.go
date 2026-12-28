package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

type config struct {
	username, password string
}

func settings() (config, error) {
	c := config{
		username: os.Getenv("ADMIN_USERNAME"),
		password: os.Getenv("ADMIN_PASSWORD"),
	}
	if c.username == "" || c.password == "" {
		return c, errors.New("必须提供环境变量 ADMIN_USERNAME 和 ADMIN_PASSWORD")
	}
	return c, nil
}

type server struct {
	config
	db       *pgxpool.Pool
	sessions adminSessions

	serviceMu sync.Mutex
	services
	changed chan struct{}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", invitation)
	mux.HandleFunc("GET /join/{$}", invitation)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.Ping(r.Context()); err != nil {
			http.Error(w, "数据库不可用", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /admin/{$}", s.dashboard)
	mux.HandleFunc("GET /admin/progress", s.admin(s.refreshProgress))
	mux.HandleFunc("POST /admin/login", s.login)
	mux.HandleFunc("POST /admin/logout", s.logout)
	mux.HandleFunc("POST /admin/services", s.admin(s.saveServices))
	mux.HandleFunc("POST /admin/models", s.admin(s.listModels))
	mux.HandleFunc("POST /admin/prompts", s.admin(s.savePrompts))
	mux.HandleFunc("POST /admin/rehearsal", s.admin(s.rehearsal))
	mux.HandleFunc("POST /admin/narrators", s.admin(s.createNarrator))
	mux.HandleFunc("POST /admin/narrators/{id}/access", s.admin(s.changeAccess))
	mux.HandleFunc("GET /api/books", s.member(s.myMemoir))
	mux.HandleFunc("GET /api/books/services", s.member(s.watchServices))
	mux.HandleFunc("GET /api/books/{book}", s.book(s.showBook))
	mux.HandleFunc("PATCH /api/books/{book}", s.book(s.editBook))
	mux.HandleFunc("POST /api/books/{book}/entries", s.book(s.addEntry))
	mux.HandleFunc("PATCH /api/books/{book}/entries/{id}", s.book(s.selectEntry))
	mux.HandleFunc("PUT /api/books/{book}/entries/{id}/transcript", s.book(s.correctTranscript))
	mux.HandleFunc("PUT /api/books/{book}/memories/{id}", s.book(s.editMemory))
	mux.HandleFunc("GET /api/books/{book}/photos/{id}", s.book(s.photo))
	mux.HandleFunc("POST /api/books/{book}/suggest/{part}", s.book(s.suggest))
	mux.HandleFunc("GET /api/books/{book}/voice", s.book(s.conversation))
	mux.HandleFunc("GET /api/books/{book}/export/{format}", s.book(s.export))
	return http.NewCrossOriginProtection().Handler(mux)
}

func run() error {
	c, err := settings()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	db, err := pgxpool.New(ctx, "")
	if err != nil {
		return errors.New("无法读取 PostgreSQL 连接配置")
	}
	defer db.Close()
	if _, err = db.Exec(ctx, schema); err != nil {
		return fmt.Errorf("初始化数据库失败，%w", err)
	}
	app := server{db: db, config: c}
	if err := app.loadServices(ctx); err != nil {
		return fmt.Errorf("读取访谈服务配置失败，%w", err)
	}
	httpd := http.Server{Addr: ":8080", Handler: app.routes(), ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan error, 1)
	go func() { stopped <- httpd.ListenAndServe() }()
	log.Println("Memoir 已启动，管理入口 /admin/，监听端口 8080")
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		return httpd.Shutdown(shutdown)
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
