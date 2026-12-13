package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/elabbas0/scp/internal/db"
	"github.com/elabbas0/scp/internal/render"
)

// View is the data every template gets.
type View struct {
	Title  string
	Desc   string
	User   *db.User
	Level  int
	Path   string
	Query  string
	Ver    string
	Site   string
	Body   string // body class
	D      any
	Notice string
}

func (s *Server) view0(r *http.Request, title string) *View {
	u := userFrom(r)
	return &View{Title: title, User: u, Level: level(u), Path: r.URL.Path, Ver: s.ver, Site: s.SiteName,
		Query: r.URL.Query().Get("q")}
}

var roman = []string{"", "I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X", "XI", "XII"}

var funcs = template.FuncMap{
	"levelName": render.LevelName,
	"ago": func(t int64) string {
		d := time.Since(time.Unix(t, 0))
		switch {
		case d < time.Minute:
			return "just now"
		case d < time.Hour:
			return plural(int(d.Minutes()), "minute") + " ago"
		case d < 48*time.Hour:
			return plural(int(d.Hours()), "hour") + " ago"
		case d < 60*24*time.Hour:
			return plural(int(d.Hours()/24), "day") + " ago"
		}
		return time.Unix(t, 0).UTC().Format("2 Jan 2006")
	},
	"date":     func(t int64) string { return time.Unix(t, 0).UTC().Format("2 Jan 2006") },
	"datetime": func(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02 15:04 UTC") },
	"iso":      func(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) },
	"cls": func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		switch s {
		case "safe", "euclid", "keter", "thaumiel", "neutralized", "explained", "apollyon", "archon", "pending", "esoteric", "decommissioned":
			return s
		}
		if s == "" {
			return "none"
		}
		return "esoteric"
	},
	"roman": func(s string) string {
		if n, err := strconv.Atoi(s); err == nil && n < len(roman) {
			return roman[n]
		}
		return s
	},
	"num": commas,
	"signed": func(n int) string {
		if n > 0 {
			return "+" + commas(n)
		}
		if n < 0 {
			return "−" + commas(-n)
		}
		return "0"
	},
	"agent": func(seed string, size int) template.HTML { return template.HTML(render.Agent(seed, size)) },
	"seq": func(a, b int) []int {
		var out []int
		for i := a; i <= b; i++ {
			out = append(out, i)
		}
		return out
	},
	"add": func(a, b int) int { return a + b },
	"o5n": func(id int64) int { return int(id%13) + 1 },
	"kindName": func(k string) string {
		switch k {
		case "scp":
			return "Anomaly"
		case "tale":
			return "Tale"
		case "goi":
			return "Group of interest"
		case "hub":
			return "Hub"
		}
		return "Page"
	},
}

func commas(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "−" + b.String()
	}
	return b.String()
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func (s *Server) parseTemplates() error {
	s.tmpl = map[string]*template.Template{}
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		return err
	}
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(f, "templates/"), ".html")
		if name == "layout" {
			continue
		}
		t, err := template.New(name).Funcs(funcs).ParseFS(templateFS, "templates/layout.html", f)
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		s.tmpl[name] = t
	}
	return nil
}

var bufPool = make(chan *bytes.Buffer, 32)

func (s *Server) render(w http.ResponseWriter, code int, name string, v *View) {
	t := s.tmpl[name]
	if t == nil {
		http.Error(w, "missing template "+name, 500)
		return
	}
	var buf *bytes.Buffer
	select {
	case buf = <-bufPool:
		buf.Reset()
	default:
		buf = new(bytes.Buffer)
	}
	defer func() {
		select {
		case bufPool <- buf:
		default:
		}
	}()
	if err := t.ExecuteTemplate(buf, "layout", v); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "template error", 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Add("Vary", "Cookie")
	if h.Get("Cache-Control") == "" {
		if v.User == nil && code == 200 {
			h.Set("Cache-Control", "public, max-age=60")
		} else {
			h.Set("Cache-Control", "private, no-cache")
		}
	}
	w.WriteHeader(code)
	w.Write(buf.Bytes())
}
