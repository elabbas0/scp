package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elabbas0/scp/internal/db"
)

var seriesNames = []struct{ Key, Name, Range string }{
	{"1", "Series I", "001–999"}, {"2", "Series II", "1000–1999"}, {"3", "Series III", "2000–2999"},
	{"4", "Series IV", "3000–3999"}, {"5", "Series V", "4000–4999"}, {"6", "Series VI", "5000–5999"},
	{"7", "Series VII", "6000–6999"}, {"8", "Series VIII", "7000–7999"}, {"9", "Series IX", "8000–8999"},
	{"10", "Series X", "9000–9999"},
	{"explained", "Explained", "-EX"}, {"joke", "Joke", "-J"}, {"decommissioned", "Decommissioned", "-D"},
	{"international", "International", "-INT"},
}

// home data is cached briefly; it is the busiest page.
// Entries are kept per clearance level, since listings hide files above it.
type homeCache struct {
	mu   sync.Mutex
	at   [6]time.Time
	data [6]map[string]any
}

var hc homeCache

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	lv := min(max(level(userFrom(r)), 0), 5)
	hc.mu.Lock()
	if time.Since(hc.at[lv]) > 30*time.Second || hc.data[lv] == nil {
		top, _ := s.db.List("scp", "top", lv, 8, 0)
		newest, _ := s.db.List("", "new", lv, 10, 0)
		tales, _ := s.db.List("tale", "top", lv, 6, 0)
		recent, _ := s.db.Recent(8, 0)
		tags, _ := s.db.TopTags(24)
		hc.data[lv] = map[string]any{"Stats": s.db.Stats(), "Top": top, "New": newest, "Tales": tales,
			"Recent": recent, "Series": seriesNames[:10], "Tags": tags,
			"GoI": s.db.Count("goi"), "Hubs": s.db.Count("hub")}
		hc.at[lv] = time.Now()
	}
	d := hc.data[lv]
	hc.mu.Unlock()
	v := s.view0(r, "")
	v.Body = "home"
	v.Desc = "An archive of the SCP Foundation: anomalous items, tales and the groups that pursue them."
	v.D = d
	s.render(w, 200, "home", v)
}

var directRe = regexp.MustCompile(`(?i)^\s*(?:scp[\s-]*)?(\d{2,4})(-[a-z]{1,4})?\s*$`)

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	lv := level(userFrom(r))
	if m := directRe.FindStringSubmatch(q); m != nil {
		n := m[1]
		for len(n) < 3 {
			n = "0" + n
		}
		slug := "scp-" + n + strings.ToLower(m[2])
		if s.db.Exists(slug) {
			http.Redirect(w, r, "/"+slug, http.StatusFound)
			return
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("p"))
	page = max(page, 1)
	var rows []db.Row
	var err error
	if q != "" {
		rows, err = s.db.Search(q, lv, 41, (page-1)*40)
	}
	if err != nil {
		rows = nil
	}
	more := len(rows) > 40
	if more {
		rows = rows[:40]
	}
	v := s.view0(r, "Search")
	if q != "" {
		v.Title = q + " — search"
	}
	v.D = map[string]any{"Q": q, "Rows": rows, "Page": page, "More": more, "Kind": "search",
		"Next": "/_/search?q=" + url.QueryEscape(q) + "&p=" + strconv.Itoa(page+1),
		"Prev": "/_/search?q=" + url.QueryEscape(q) + "&p=" + strconv.Itoa(page-1)}
	s.render(w, 200, "list", v)
}

func (s *Server) random(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if !contains(kinds, kind) {
		kind = "scp"
	}
	slug := s.db.Random(kind, level(userFrom(r)))
	if slug == "" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/"+slug, http.StatusFound)
}

func (s *Server) recent(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("p"))
	page = max(page, 1)
	changes, _ := s.db.Recent(51, (page-1)*50)
	more := len(changes) > 50
	if more {
		changes = changes[:50]
	}
	v := s.view0(r, "Recent changes")
	v.D = map[string]any{"Changes": changes, "Page": page, "More": more, "Level": level(userFrom(r))}
	s.render(w, 200, "recent", v)
}

func (s *Server) series(w http.ResponseWriter, r *http.Request) {
	n := r.PathValue("n")
	name, rng := "", ""
	for _, sn := range seriesNames {
		if sn.Key == n {
			name, rng = sn.Name, sn.Range
		}
	}
	if name == "" {
		s.missing(w, r, "series-"+n)
		return
	}
	rows, _ := s.db.Series(n, level(userFrom(r)))
	// group by hundreds for the index
	type group struct {
		Label string
		Rows  []db.Row
	}
	var groups []group
	for _, row := range rows {
		label := ""
		if row.Num > 0 && len(n) <= 2 {
			lo := row.Num / 100 * 100
			label = fmt.Sprintf("%03d–%03d", max(lo, 1), lo+99)
		}
		if len(groups) == 0 || groups[len(groups)-1].Label != label {
			groups = append(groups, group{Label: label})
		}
		groups[len(groups)-1].Rows = append(groups[len(groups)-1].Rows, row)
	}
	v := s.view0(r, name)
	v.D = map[string]any{"Name": name, "Range": rng, "Groups": groups, "Count": len(rows), "Series": seriesNames, "Key": n}
	s.render(w, 200, "series", v)
}

var listTitles = map[string]string{"scp": "Anomalies", "tale": "Tales", "goi": "Groups of interest", "hub": "Hubs", "page": "Pages", "all": "All pages"}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	title, ok := listTitles[kind]
	if !ok {
		s.missing(w, r, kind)
		return
	}
	if kind == "all" {
		kind = ""
	}
	sort := r.URL.Query().Get("sort")
	if sort != "new" && sort != "title" && sort != "updated" {
		sort = "top"
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("p"))
	page = max(page, 1)
	rows, _ := s.db.List(kind, sort, level(userFrom(r)), 101, (page-1)*100)
	more := len(rows) > 100
	if more {
		rows = rows[:100]
	}
	base := r.URL.Path + "?sort=" + sort + "&p="
	v := s.view0(r, title)
	v.D = map[string]any{"Heading": title, "Rows": rows, "Sort": sort, "Page": page, "More": more, "Kind": "list",
		"Total": s.db.Count(kind), "Next": base + strconv.Itoa(page+1), "Prev": base + strconv.Itoa(page-1), "Self": r.URL.Path}
	s.render(w, 200, "list", v)
}

func (s *Server) tags(w http.ResponseWriter, r *http.Request) {
	tags, _ := s.db.TopTags(400)
	v := s.view0(r, "Tags")
	v.D = map[string]any{"Tags": tags}
	s.render(w, 200, "tags", v)
}

func (s *Server) tag(w http.ResponseWriter, r *http.Request) {
	tag := r.PathValue("tag")
	page, _ := strconv.Atoi(r.URL.Query().Get("p"))
	page = max(page, 1)
	rows, total, _ := s.db.Tagged(tag, level(userFrom(r)), 101, (page-1)*100)
	more := len(rows) > 100
	if more {
		rows = rows[:100]
	}
	v := s.view0(r, "Tagged "+tag)
	v.D = map[string]any{"Heading": "Tagged “" + tag + "”", "Rows": rows, "Page": page, "More": more, "Kind": "tag",
		"Total": total, "Next": fmt.Sprintf("/_/tag/%s?p=%d", url.PathEscape(tag), page+1), "Prev": fmt.Sprintf("/_/tag/%s?p=%d", url.PathEscape(tag), page-1)}
	s.render(w, 200, "list", v)
}

func (s *Server) user(w http.ResponseWriter, r *http.Request) {
	u, err := s.db.UserByName(r.PathValue("name"))
	if err != nil {
		s.missing(w, r, "user:"+r.PathValue("name"))
		return
	}
	pages, _ := s.db.ByOwner(u.ID, level(userFrom(r)), 100)
	v := s.view0(r, u.Name)
	v.D = map[string]any{"U": u, "Pages": pages}
	s.render(w, 200, "user", v)
}

func (s *Server) author(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	rows, _ := s.db.ByAuthor(name, level(userFrom(r)), 300)
	if len(rows) == 0 {
		s.missing(w, r, "author:"+name)
		return
	}
	v := s.view0(r, name)
	v.D = map[string]any{"Heading": "Pages by " + name, "Rows": rows, "Page": 1, "Kind": "author", "Total": len(rows)}
	s.render(w, 200, "list", v)
}

// ---- O5 command terminal ----

func (s *Server) o5(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if level(u) < 4 {
		s.db.Audit(u, "o5-intrusion", r.URL.Path, s.clientIP(r))
		v := s.view0(r, "Terminal locked")
		v.Body = "denied"
		v.D = map[string]any{"Slug": "o5-command", "Need": 5, "Terminal": true}
		s.render(w, 403, "denied", v)
		return
	}
	users, _ := s.db.Users(500, 0)
	audit, _ := s.db.AuditLog(60)
	recent, _ := s.db.Recent(15, 0)
	v := s.view0(r, "O5 Command")
	v.Body = "terminal"
	v.D = map[string]any{"Users": users, "Audit": audit, "Recent": recent, "Stats": s.db.Stats(),
		"Now": time.Now().UTC().Format("2006-01-02 15:04:05 UTC"), "Session": fmt.Sprintf("%X", time.Now().UnixNano()&0xFFFFFF),
		"Notice": r.URL.Query().Get("ok")}
	s.render(w, 200, "o5", v)
}

func (s *Server) o5User(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if level(u) < 4 {
		s.errorPage(w, r, 403, "Unauthorised.")
		return
	}
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	t, err := s.db.User(id)
	if err != nil {
		s.errorPage(w, r, 404, "No such personnel file.")
		return
	}
	if t.ID == u.ID {
		s.errorPage(w, r, 403, "You cannot change your own clearance.")
		return
	}
	// Level 4 may manage personnel below Level 4, up to Level 3.
	if u.Level < 5 && t.Level >= 4 {
		s.errorPage(w, r, 403, "That file is above your clearance.")
		return
	}
	if lv := r.FormValue("level"); lv != "" {
		n, _ := strconv.Atoi(lv)
		maxLv := 5
		if u.Level < 5 {
			maxLv = 3
		}
		n = min(max(n, 0), maxLv)
		if n != t.Level {
			s.db.SetLevel(t.ID, n)
			s.db.Audit(u, "clearance", t.Name, fmt.Sprintf("%d → %d", t.Level, n))
		}
	}
	if b := r.FormValue("ban"); b != "" {
		s.db.SetBanned(t.ID, b == "1")
		action := "reinstate"
		if b == "1" {
			action = "suspend"
		}
		s.db.Audit(u, action, t.Name, "")
	}
	http.Redirect(w, r, "/_/o5?ok="+url.QueryEscape(t.Name)+"#personnel", http.StatusSeeOther)
}
