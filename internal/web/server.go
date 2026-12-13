// Package web serves the wiki.
package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/elabbas0/scp/internal/db"
	"github.com/elabbas0/scp/internal/render"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

//go:embed help.md
var helpSource string

type Server struct {
	db         *db.DB
	tmpl       map[string]*template.Template
	static     map[string]*asset
	ver        string // static version for cache busting
	help       render.Result
	limiter    *limiter
	Secure     bool // set cookies Secure (behind HTTPS)
	TrustProxy bool // take client addresses from X-Forwarded-For
	SiteName   string
}

type asset struct {
	body, gz []byte
	ctype    string
	etag     string
}

func New(d *db.DB) (*Server, error) {
	s := &Server{db: d, static: map[string]*asset{}, limiter: newLimiter(20, 10*time.Minute), SiteName: "SCP Foundation"}
	h := sha256.New()
	err := fs.WalkDir(staticFS, "static", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, _ := staticFS.ReadFile(p)
		var gz bytes.Buffer
		w, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		w.Write(b)
		w.Close()
		sum := sha256.Sum256(b)
		h.Write(sum[:])
		a := &asset{body: b, ctype: mime.TypeByExtension(path.Ext(p)), etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
		if gz.Len() < len(b)*9/10 {
			a.gz = gz.Bytes()
		}
		s.static[strings.TrimPrefix(p, "static/")] = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.ver = hex.EncodeToString(h.Sum(nil)[:5])
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}
	s.help = render.Markdown(helpSource, nil)
	return s, nil
}

type ctxKey struct{}

func userFrom(r *http.Request) *db.User {
	u, _ := r.Context().Value(ctxKey{}).(*db.User)
	return u
}

func level(u *db.User) int {
	if u == nil {
		return 0
	}
	return u.Level
}

// Handler returns the root handler with middleware applied.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", s.home)
	m.HandleFunc("GET /_/s/{file}", s.serveStatic)
	m.HandleFunc("GET /favicon.ico", s.favicon)
	m.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "User-agent: *\nDisallow: /*/edit\nDisallow: /*/history\nDisallow: /*/diff\nDisallow: /*/source\nDisallow: /_/\n")
	})

	m.HandleFunc("GET /_/login", s.loginForm)
	m.HandleFunc("POST /_/login", s.login)
	m.HandleFunc("GET /_/register", s.registerForm)
	m.HandleFunc("POST /_/register", s.register)
	m.HandleFunc("POST /_/logout", s.logout)
	m.HandleFunc("GET /_/account", s.account)
	m.HandleFunc("POST /_/account", s.accountSave)

	m.HandleFunc("GET /_/search", s.search)
	m.HandleFunc("GET /_/random", s.random)
	m.HandleFunc("GET /_/recent", s.recent)
	m.HandleFunc("GET /_/series/{n}", s.series)
	m.HandleFunc("GET /_/list/{kind}", s.list)
	m.HandleFunc("GET /_/tags", s.tags)
	m.HandleFunc("GET /_/tag/{tag}", s.tag)
	m.HandleFunc("GET /_/user/{name}", s.user)
	m.HandleFunc("GET /_/author/{name}", s.author)
	m.HandleFunc("GET /_/new", s.newPage)
	m.HandleFunc("GET /_/help", s.helpPage)
	m.HandleFunc("GET /_/o5", s.o5)
	m.HandleFunc("POST /_/o5/user", s.o5User)

	m.HandleFunc("GET /{slug}", s.view)
	m.HandleFunc("GET /{slug}/edit", s.editForm)
	m.HandleFunc("POST /{slug}/edit", s.editSave)
	m.HandleFunc("GET /{slug}/history", s.history)
	m.HandleFunc("GET /{slug}/source", s.source)
	m.HandleFunc("GET /{slug}/diff", s.diff)
	m.HandleFunc("POST /{slug}/vote", s.vote)
	m.HandleFunc("POST /{slug}/revert", s.revert)
	m.HandleFunc("POST /{slug}/settings", s.settings)
	m.HandleFunc("POST /{slug}/delete", s.deletePage)

	cop := http.NewCrossOriginProtection()
	return s.recoverer(s.headers(cop.Handler(s.auth(gzipped(m)))))
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Printf("panic %s: %v", r.URL.Path, v)
				http.Error(w, "Internal error", 500)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

const csp = "default-src 'self'; img-src 'self' data: https:; style-src 'self' 'unsafe-inline'; script-src 'self'; " +
	"font-src 'self' data: https://scp-wiki.wdfiles.com; connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; " +
	"base-uri 'none'; form-action 'self'; object-src 'none'"

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

const cookieName = "sid"

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookieName); err == nil && c.Value != "" && !strings.HasPrefix(r.URL.Path, "/_/s/") {
			if u, err := s.db.SessionUser(c.Value); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) setSession(w http.ResponseWriter, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: s.Secure, SameSite: http.SameSiteLaxMode})
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	a := s.static[r.PathValue("file")]
	if a == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("ETag", a.etag)
	h.Set("Vary", "Accept-Encoding")
	if r.URL.Query().Get("v") != "" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	if r.Header.Get("If-None-Match") == a.etag {
		w.WriteHeader(304)
		return
	}
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		if g, ok := w.(interface{ NoGzip() }); ok {
			g.NoGzip()
		}
		w.Write(a.gz)
		return
	}
	w.Write(a.body)
}

func (s *Server) favicon(w http.ResponseWriter, r *http.Request) {
	r.SetPathValue("file", "logo.svg")
	s.serveStatic(w, r)
}

// ---- gzip ----

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, 5); return w }}

type gzWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	decided bool
	off     bool
}

func (g *gzWriter) NoGzip() { g.off = true }

func (g *gzWriter) WriteHeader(code int) {
	if !g.decided {
		g.decided = true
		h := g.Header()
		ct := h.Get("Content-Type")
		if !g.off && code != 304 && code != 204 && h.Get("Content-Encoding") == "" &&
			(ct == "" || strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "svg")) {
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			h.Add("Vary", "Accept-Encoding")
			g.gz = gzPool.Get().(*gzip.Writer)
			g.gz.Reset(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzWriter) Write(b []byte) (int, error) {
	if !g.decided {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(200)
	}
	if g.gz != nil {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func gzipped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(&gzWriter{ResponseWriter: w, off: true}, r)
			return
		}
		g := &gzWriter{ResponseWriter: w}
		next.ServeHTTP(g, r)
		if g.gz != nil {
			g.gz.Close()
			gzPool.Put(g.gz)
		}
	})
}

// ---- rate limiting for auth endpoints ----

type limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: n, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	h := l.hits[key]
	i := 0
	for i < len(h) && now.Sub(h[i]) > l.window {
		i++
	}
	h = h[i:]
	if len(h) >= l.n {
		l.hits[key] = h
		return false
	}
	l.hits[key] = append(h, now)
	if len(l.hits) > 50000 {
		l.hits = map[string][]time.Time{}
	}
	return true
}

func (s *Server) clientIP(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" && s.TrustProxy {
		ip, _, _ := strings.Cut(f, ",")
		return strings.TrimSpace(ip)
	}
	ip := r.RemoteAddr
	if i := strings.LastIndexByte(ip, ':'); i > 0 {
		ip = ip[:i]
	}
	return ip
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, code int, msg string) {
	v := s.view0(r, fmt.Sprint(code))
	v.D = map[string]any{"Code": code, "Msg": msg}
	s.render(w, code, "error", v)
}
