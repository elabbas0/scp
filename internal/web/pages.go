package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/elabbas0/scp/internal/db"
	"github.com/elabbas0/scp/internal/render"
)

var kinds = []string{"scp", "tale", "goi", "hub", "page"}

// Permissions. Levels: 0 visitor, 1 confidential (new account), 2 restricted
// (author), 3 secret (editor), 4 top secret (moderator), 5 thaumiel (O5).

func canCreate(u *db.User, slug string) bool {
	if u == nil || u.Banned {
		return false
	}
	return u.Level >= 2 || (u.Level >= 1 && strings.HasPrefix(slug, "sandbox:"))
}

func canEdit(u *db.User, p *db.Page) bool {
	if u == nil || u.Banned {
		return false
	}
	if p == nil {
		return false
	}
	if u.Level < p.MinLevel || (p.Locked && u.Level < 4) {
		return false
	}
	if u.Level >= 3 {
		return true
	}
	return p.OwnerID == u.ID && u.Level >= 1
}

// canInspect reports whether u may read source and history, which contain
// every restricted section of the page.
func canInspect(u *db.User, p *db.Page) bool {
	return level(u) >= max(p.MinLevel, p.Meta.MaxLevel)
}

func (s *Server) load(w http.ResponseWriter, r *http.Request) (*db.Page, bool) {
	slug := r.PathValue("slug")
	p, err := s.db.Page(slug)
	if errors.Is(err, db.ErrNotFound) {
		if n := render.Slug(slug); n != slug && n != "" {
			http.Redirect(w, r, "/"+n+strings.TrimPrefix(r.URL.Path, "/"+slug), http.StatusMovedPermanently)
			return nil, false
		}
		s.missing(w, r, slug)
		return nil, false
	}
	if err != nil {
		s.errorPage(w, r, 500, "The archive could not be read.")
		return nil, false
	}
	if level(userFrom(r)) < p.MinLevel {
		s.denied(w, r, p)
		return nil, false
	}
	return p, true
}

func (s *Server) missing(w http.ResponseWriter, r *http.Request, slug string) {
	v := s.view0(r, "Not found")
	v.Body = "notfound"
	v.D = map[string]any{"Slug": slug, "CanCreate": canCreate(userFrom(r), slug)}
	s.render(w, 404, "notfound", v)
}

func (s *Server) denied(w http.ResponseWriter, r *http.Request, p *db.Page) {
	u := userFrom(r)
	if u != nil {
		s.db.Audit(u, "denied", p.Slug, fmt.Sprintf("level %d < %d", u.Level, p.MinLevel))
	}
	v := s.view0(r, "Access denied")
	v.Body = "denied"
	v.D = map[string]any{"Slug": p.Slug, "Need": p.MinLevel}
	s.render(w, 403, "denied", v)
}

func (s *Server) view(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	lv := level(u)
	vote := 0
	if u != nil {
		vote = s.db.UserVote(p.ID, u.ID)
	}
	etag := fmt.Sprintf(`"%d.%d.%d.%d.%d.%s"`, p.ID, p.Rev, p.Rating, lv, vote, s.ver)
	if u != nil {
		etag = fmt.Sprintf(`"%d.%d.%d.%d.%d.%s.u%d"`, p.ID, p.Rev, p.Rating, lv, vote, s.ver, u.ID)
	}
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	title := p.Title
	if p.Subtitle != "" {
		title += " · " + p.Subtitle
	}
	v := s.view0(r, title)
	v.Body = "page-" + p.Kind
	v.D = map[string]any{
		"P":        p,
		"HTML":     template.HTML(render.Clear(p.HTML, lv)),
		"CSS":      template.CSS(p.CSS),
		"Vote":     vote,
		"CanEdit":  canEdit(u, p),
		"CanVote":  u != nil && u.Level >= 1 && !u.Banned,
		"Inspect":  canInspect(u, p),
		"Restrict": p.Meta.MaxLevel > lv,
		"Mod":      lv >= 4,
		"Kinds":    kinds,
	}
	s.render(w, 200, "page", v)
}

// ---- editing ----

type editData struct {
	Slug, Title, Subtitle, Kind, Format, Source, CSS, Tags, Comment string
	MinLevel                                                        int
	Locked, New, Mod                                                bool
	Preview                                                         template.HTML
	PreviewCSS                                                      template.CSS
	Error                                                           string
	Kinds                                                           []string
	P                                                               *db.Page
}

const starter = `---
item: SCP-XXXX
class: Euclid
disruption: Dark
risk: Notice
clearance: 2
---

**Special Containment Procedures:**

**Description:**

:::collapsible Addendum XXXX-1
:::

:::clearance 4
Material only Level 4 personnel will see.
:::
`

func (s *Server) editForm(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	u := userFrom(r)
	if u == nil {
		http.Redirect(w, r, "/_/login?next=/"+slug+"/edit", http.StatusSeeOther)
		return
	}
	p, err := s.db.Page(slug)
	d := &editData{Slug: slug, Kinds: kinds, Mod: u.Level >= 4}
	if errors.Is(err, db.ErrNotFound) {
		if render.Slug(slug) != slug || slug == "" {
			http.Redirect(w, r, "/"+render.Slug(slug)+"/edit", http.StatusSeeOther)
			return
		}
		if !canCreate(u, slug) {
			s.errorPage(w, r, 403, "Your clearance does not allow creating pages here. Level 1 personnel may create pages named sandbox:something.")
			return
		}
		d.New, d.Format, d.Kind = true, "md", "page"
		d.Title = strings.TrimPrefix(slug, "sandbox:")
		if strings.HasPrefix(slug, "scp-") {
			d.Kind, d.Title = "scp", strings.ToUpper(slug)
			d.Source = strings.Replace(starter, "SCP-XXXX", strings.ToUpper(slug), 1)
			d.Source = strings.ReplaceAll(d.Source, "XXXX", strings.TrimPrefix(slug, "scp-"))
		}
	} else if err != nil {
		s.errorPage(w, r, 500, "The archive could not be read.")
		return
	} else {
		if !canEdit(u, p) {
			s.errorPage(w, r, 403, "Your clearance does not allow editing this file.")
			return
		}
		rev, err := s.db.Revision(p.ID, 0)
		if err != nil {
			s.errorPage(w, r, 500, "The latest revision could not be read.")
			return
		}
		d.P = p
		d.Title, d.Subtitle, d.Kind, d.Format = p.Title, p.Subtitle, p.Kind, p.Format
		d.Source, d.CSS, d.Tags = rev.Source, rev.CSS, strings.Join(p.Tags, " ")
		d.MinLevel, d.Locked = p.MinLevel, p.Locked
	}
	v := s.view0(r, "Editing "+d.Title)
	v.Body = "editing"
	v.D = d
	s.render(w, 200, "edit", v)
}

var numRe = regexp.MustCompile(`^scp-(\d{1,5})`)

func (s *Server) editSave(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	u := userFrom(r)
	if u == nil {
		http.Redirect(w, r, "/_/login?next=/"+slug+"/edit", http.StatusSeeOther)
		return
	}
	p, err := s.db.Page(slug)
	isNew := errors.Is(err, db.ErrNotFound)
	if !isNew && err != nil {
		s.errorPage(w, r, 500, "The archive could not be read.")
		return
	}
	if isNew && (!canCreate(u, slug) || render.Slug(slug) != slug) || !isNew && !canEdit(u, p) {
		s.errorPage(w, r, 403, "Your clearance does not allow this edit.")
		return
	}
	d := &editData{
		Slug: slug, Kinds: kinds, Mod: u.Level >= 4, New: isNew, P: p,
		Title:    strings.TrimSpace(r.FormValue("title")),
		Subtitle: strings.TrimSpace(r.FormValue("subtitle")),
		Kind:     r.FormValue("kind"),
		Source:   strings.ReplaceAll(r.FormValue("source"), "\r\n", "\n"),
		CSS:      strings.ReplaceAll(r.FormValue("css"), "\r\n", "\n"),
		Tags:     strings.TrimSpace(r.FormValue("tags")),
		Comment:  strings.TrimSpace(r.FormValue("comment")),
		Format:   "md",
	}
	if p != nil {
		d.Format = p.Format
		d.MinLevel, d.Locked = p.MinLevel, p.Locked
	}
	if d.Mod {
		d.MinLevel, _ = strconv.Atoi(r.FormValue("min_level"))
		d.MinLevel = min(max(d.MinLevel, 0), u.Level)
		d.Locked = r.FormValue("locked") == "on"
	}
	if !contains(kinds, d.Kind) || (!isNew && u.Level < 3) {
		if p != nil {
			d.Kind = p.Kind
		} else if !contains(kinds, d.Kind) {
			d.Kind = "page"
		}
	}
	fail := func(msg string) {
		d.Error = msg
		v := s.view0(r, "Editing "+d.Title)
		v.Body = "editing"
		v.D = d
		s.render(w, 400, "edit", v)
	}
	switch {
	case d.Title == "" || utf8.RuneCountInString(d.Title) > 200:
		fail("A title of up to 200 characters is required.")
		return
	case len(d.Source) > 2<<20:
		fail("The source is over 2 MB.")
		return
	case len(d.CSS) > 200<<10:
		fail("The stylesheet is over 200 KB.")
		return
	case len(d.Comment) > 500:
		fail("Keep the edit summary under 500 characters.")
		return
	}

	res := s.renderSource(d.Format, d.Source, p)
	if r.FormValue("action") == "preview" {
		d.Preview = template.HTML(render.Clear(res.HTML, u.Level))
		d.PreviewCSS = template.CSS(render.ScopeCSS(d.CSS))
		v := s.view0(r, "Previewing "+d.Title)
		v.Body = "editing"
		v.D = d
		s.render(w, 200, "edit", v)
		return
	}

	np := &db.Page{Slug: slug, Kind: d.Kind, Title: d.Title, Subtitle: d.Subtitle, Format: d.Format,
		HTML: res.HTML, CSS: render.ScopeCSS(d.CSS), Meta: res.Meta, MinLevel: d.MinLevel, Locked: d.Locked,
		ObjClass: res.Meta.Class, Tags: parseTags(d.Tags)}
	if p != nil {
		np.Author, np.Origin, np.BaseRating, np.CreatedAt, np.OwnerID = p.Author, p.Origin, p.BaseRating, p.CreatedAt, p.OwnerID
		np.Series, np.Num = p.Series, p.Num
	} else {
		np.Author, np.OwnerID = u.Name, u.ID
	}
	if np.Kind == "scp" && np.Num == 0 {
		if m := numRe.FindStringSubmatch(slug); m != nil {
			n, _ := strconv.Atoi(m[1])
			np.Num = int64(n)
			np.Series = seriesOf(n, slug)
		}
	}
	err = s.db.SaveEdit(&db.Edit{Page: np, Source: d.Source, RawCSS: d.CSS, Text: res.Text,
		UserID: u.ID, User: u.Name, Comment: d.Comment})
	if err != nil {
		fail("Saving failed: " + err.Error())
		return
	}
	if isNew {
		s.db.Audit(u, "create", slug, "")
	}
	http.Redirect(w, r, "/"+slug, http.StatusSeeOther)
}

func seriesOf(n int, slug string) string {
	switch {
	case strings.HasSuffix(slug, "-j"):
		return "joke"
	case strings.HasSuffix(slug, "-ex"):
		return "explained"
	case n < 1000:
		return "1"
	}
	return strconv.Itoa(n/1000 + 1)
}

func (s *Server) renderSource(format, src string, p *db.Page) render.Result {
	if format == "html" {
		var base render.Meta
		if p != nil {
			base = p.Meta
		}
		return render.Legacy(src, base, s.db.Exists)
	}
	return render.Markdown(src, s.db.Exists)
}

func parseTags(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == ',' }) {
		t = render.Slug(t)
		if t != "" && !seen[t] && len(out) < 40 {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// ---- history ----

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if !canInspect(u, p) {
		s.errorPage(w, r, 403, fmt.Sprintf("The history of this file contains Level %d material.", p.Meta.MaxLevel))
		return
	}
	revs, err := s.db.Revisions(p.ID)
	if err != nil {
		s.errorPage(w, r, 500, "The history could not be read.")
		return
	}
	v := s.view0(r, "History of "+p.Title)
	v.D = map[string]any{"P": p, "Revs": revs, "CanRevert": level(u) >= 3 && canEdit(u, p)}
	s.render(w, 200, "history", v)
}

func (s *Server) source(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	if !canInspect(userFrom(r), p) {
		s.errorPage(w, r, 403, fmt.Sprintf("The source of this file contains Level %d material.", p.Meta.MaxLevel))
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("rev"))
	rev, err := s.db.Revision(p.ID, n)
	if err != nil {
		s.errorPage(w, r, 404, "No such revision.")
		return
	}
	v := s.view0(r, "Source of "+p.Title)
	v.D = map[string]any{"P": p, "Rev": rev}
	s.render(w, 200, "source", v)
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	if !canInspect(userFrom(r), p) {
		s.errorPage(w, r, 403, "This history contains restricted material.")
		return
	}
	q := r.URL.Query()
	b, _ := strconv.Atoi(q.Get("b"))
	if b == 0 {
		b = p.Rev
	}
	a, _ := strconv.Atoi(q.Get("a"))
	if a == 0 {
		a = b - 1
	}
	ra, err1 := s.db.Revision(p.ID, a)
	rb, err2 := s.db.Revision(p.ID, b)
	if err1 != nil || err2 != nil {
		s.errorPage(w, r, 404, "No such revision.")
		return
	}
	lines, add, del := Diff(ra.Source+"\n"+cssMark(ra.CSS), rb.Source+"\n"+cssMark(rb.CSS))
	v := s.view0(r, "Changes to "+p.Title)
	v.D = map[string]any{"P": p, "A": ra, "B": rb, "Lines": lines, "Add": add, "Del": del}
	s.render(w, 200, "diff", v)
}

func cssMark(css string) string {
	if css == "" {
		return ""
	}
	return "\n/* ---- page stylesheet ---- */\n" + css
}

func (s *Server) revert(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if level(u) < 3 || !canEdit(u, p) {
		s.errorPage(w, r, 403, "Reverting requires Level 3 clearance.")
		return
	}
	n, _ := strconv.Atoi(r.FormValue("rev"))
	rev, err := s.db.Revision(p.ID, n)
	if err != nil {
		s.errorPage(w, r, 404, "No such revision.")
		return
	}
	res := s.renderSource(rev.Format, rev.Source, p)
	np := *p
	np.Title, np.Format, np.HTML, np.CSS, np.Meta = rev.Title, rev.Format, res.HTML, render.ScopeCSS(rev.CSS), res.Meta
	np.ObjClass = res.Meta.Class
	if p.Kind != "scp" {
		np.ObjClass = ""
	}
	err = s.db.SaveEdit(&db.Edit{Page: &np, Source: rev.Source, RawCSS: rev.CSS, Text: res.Text, UserID: u.ID, User: u.Name,
		Comment: fmt.Sprintf("Reverted to revision %d", n)})
	if err != nil {
		s.errorPage(w, r, 500, "Revert failed.")
		return
	}
	http.Redirect(w, r, "/"+p.Slug+"/history", http.StatusSeeOther)
}

// ---- votes and moderation ----

func (s *Server) vote(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if u == nil || u.Level < 1 {
		http.Redirect(w, r, "/_/login?next=/"+p.Slug, http.StatusSeeOther)
		return
	}
	v, _ := strconv.Atoi(r.FormValue("v"))
	v = min(max(v, -1), 1)
	if s.db.UserVote(p.ID, u.ID) == v {
		v = 0 // pressing the same button again withdraws the vote
	}
	rating, err := s.db.Vote(p.ID, u.ID, v)
	if err != nil {
		s.errorPage(w, r, 500, "Vote failed.")
		return
	}
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `{"rating":%d,"vote":%d}`, rating, v)
		return
	}
	http.Redirect(w, r, "/"+p.Slug, http.StatusSeeOther)
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if level(u) < 4 {
		s.errorPage(w, r, 403, "Page settings require Level 4 clearance.")
		return
	}
	lv, _ := strconv.Atoi(r.FormValue("min_level"))
	lv = min(max(lv, 0), u.Level)
	kind := r.FormValue("kind")
	if !contains(kinds, kind) {
		kind = p.Kind
	}
	locked := r.FormValue("locked") == "on"
	if err := s.db.Settings(p.ID, lv, locked, kind); err != nil {
		s.errorPage(w, r, 500, "Saving settings failed.")
		return
	}
	s.db.Audit(u, "settings", p.Slug, fmt.Sprintf("level %d, locked %v, kind %s", lv, locked, kind))
	if nn := render.Slug(r.FormValue("rename")); nn != "" && nn != p.Slug {
		if s.db.Exists(nn) {
			s.errorPage(w, r, 409, "A page named "+nn+" already exists.")
			return
		}
		if err := s.db.Rename(p.ID, nn); err != nil {
			s.errorPage(w, r, 500, "Rename failed.")
			return
		}
		s.db.Audit(u, "rename", p.Slug, nn)
		http.Redirect(w, r, "/"+nn, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/"+p.Slug, http.StatusSeeOther)
}

func (s *Server) deletePage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if level(u) < 4 {
		s.errorPage(w, r, 403, "Deleting requires Level 4 clearance.")
		return
	}
	if r.FormValue("confirm") != p.Slug {
		s.errorPage(w, r, 400, "Type the page name to confirm deletion.")
		return
	}
	if err := s.db.Delete(p.ID); err != nil {
		s.errorPage(w, r, 500, "Delete failed.")
		return
	}
	s.db.Audit(u, "delete", p.Slug, p.Title)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) newPage(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if u == nil {
		http.Redirect(w, r, "/_/login?next=/_/new", http.StatusSeeOther)
		return
	}
	if name := r.URL.Query().Get("name"); name != "" {
		if slug := render.Slug(name); slug != "" {
			http.Redirect(w, r, "/"+slug+"/edit", http.StatusSeeOther)
			return
		}
	}
	v := s.view0(r, "New page")
	s.render(w, 200, "new", v)
}

func (s *Server) helpPage(w http.ResponseWriter, r *http.Request) {
	v := s.view0(r, "Writing guide")
	v.D = map[string]any{"HTML": template.HTML(render.Clear(s.help.HTML, level(userFrom(r))))}
	s.render(w, 200, "help", v)
}
