package db

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/elabbas0/scp/internal/render"
)

type Page struct {
	ID         int64
	Slug       string
	Kind       string // scp, tale, goi, hub, page
	Title      string
	Subtitle   string
	Format     string // md or html
	HTML       string
	CSS        string // scoped, ready to serve
	Meta       render.Meta
	MinLevel   int
	Locked     bool
	Series     string
	Num        int64
	ObjClass   string
	Author     string
	OwnerID    int64
	Origin     string
	BaseRating int
	Rating     int
	Rev        int
	LocalEdits int
	Tags       []string
	CreatedAt  int64
	UpdatedAt  int64
}

// Row is the light form of a page used in listings.
type Row struct {
	Slug      string
	Kind      string
	Title     string
	Subtitle  string
	ObjClass  string
	Author    string
	Rating    int
	MinLevel  int
	Num       int64
	CreatedAt int64
	UpdatedAt int64
	Snippet   string
}

const pageCols = `id,slug,kind,title,subtitle,format,html,css,meta,min_level,locked,series,coalesce(num,0),obj_class,author,coalesce(owner_id,0),origin,base_rating,rating,rev,local_edits,tags,created_at,updated_at`

func scanPage(s interface{ Scan(...any) error }) (*Page, error) {
	var p Page
	var meta, tags string
	var locked int
	err := s.Scan(&p.ID, &p.Slug, &p.Kind, &p.Title, &p.Subtitle, &p.Format, &p.HTML, &p.CSS, &meta, &p.MinLevel,
		&locked, &p.Series, &p.Num, &p.ObjClass, &p.Author, &p.OwnerID, &p.Origin, &p.BaseRating, &p.Rating, &p.Rev,
		&p.LocalEdits, &tags, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Meta = render.ParseMeta(meta)
	p.Locked = locked != 0
	p.Tags = strings.Fields(tags)
	return &p, nil
}

func (d *DB) Page(slug string) (*Page, error) {
	return scanPage(d.R.QueryRow(`SELECT `+pageCols+` FROM pages WHERE slug=?`, slug))
}

func (d *DB) Exists(slug string) bool {
	var n int
	d.R.QueryRow(`SELECT 1 FROM pages WHERE slug=?`, slug).Scan(&n)
	return n == 1
}

// Slugs returns every page slug, for bulk link checking during imports.
func (d *DB) Slugs() (map[string]bool, error) {
	rows, err := d.R.Query(`SELECT slug FROM pages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		m[s] = true
	}
	return m, rows.Err()
}

// Edit describes a change to a page made by a person or an import.
type Edit struct {
	Page    *Page  // fields to store; ID is set on return
	Source  string // as written
	RawCSS  string // as written
	Text    string // plain text for search
	UserID  int64
	User    string
	Comment string
	Import  bool // import edits do not count as local edits
}

// Save writes a page and a new revision in tx.
func Save(tx *sql.Tx, e *Edit) error {
	p := e.Page
	t := now()
	if !e.Import || p.UpdatedAt == 0 {
		p.UpdatedAt = t
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = t
	}
	var id int64
	var rev, localEdits int
	err := tx.QueryRow(`SELECT id, rev, local_edits FROM pages WHERE slug=?`, p.Slug).Scan(&id, &rev, &localEdits)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !e.Import {
		localEdits++
	}
	var num any
	if p.Num > 0 {
		num = p.Num
	}
	var owner any
	if p.OwnerID > 0 {
		owner = p.OwnerID
	}
	tags := strings.Join(p.Tags, " ")
	if id == 0 {
		res, err := tx.Exec(`INSERT INTO pages(slug,kind,title,subtitle,format,html,css,meta,min_level,locked,series,num,obj_class,author,owner_id,origin,base_rating,rating,rev,local_edits,tags,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?)`,
			p.Slug, p.Kind, p.Title, p.Subtitle, p.Format, p.HTML, p.CSS, p.Meta.JSON(), p.MinLevel, b2i(p.Locked),
			p.Series, num, p.ObjClass, p.Author, owner, p.Origin, p.BaseRating, p.BaseRating, localEdits, tags, p.CreatedAt, p.UpdatedAt)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		rev = 1
	} else {
		rev++
		_, err := tx.Exec(`UPDATE pages SET kind=?,title=?,subtitle=?,format=?,html=?,css=?,meta=?,min_level=?,locked=?,series=?,num=?,obj_class=?,author=?,origin=?,
			base_rating=?, rating=?+(SELECT coalesce(sum(v),0) FROM votes WHERE page_id=?), rev=?,local_edits=?,tags=?,updated_at=? WHERE id=?`,
			p.Kind, p.Title, p.Subtitle, p.Format, p.HTML, p.CSS, p.Meta.JSON(), p.MinLevel, b2i(p.Locked), p.Series, num,
			p.ObjClass, p.Author, p.Origin, p.BaseRating, p.BaseRating, id, rev, localEdits, tags, p.UpdatedAt, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM tags WHERE page_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM fts WHERE rowid=?`, id); err != nil {
			return err
		}
	}
	p.ID, p.Rev = id, rev
	for _, tg := range p.Tags {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tags(tag,page_id) VALUES(?,?)`, tg, id); err != nil {
			return err
		}
	}
	text := e.Text
	if len(text) > 300_000 {
		text = text[:300_000]
	}
	if _, err := tx.Exec(`INSERT INTO fts(rowid,title,body) VALUES(?,?,?)`, id, p.Title+" "+p.Subtitle, text); err != nil {
		return err
	}
	var uid any
	if e.UserID > 0 {
		uid = e.UserID
	}
	at := t
	if e.Import {
		at = p.UpdatedAt
	}
	_, err = tx.Exec(`INSERT INTO revisions(page_id,rev,user_id,user_name,at,comment,title,format,source,css) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, rev, uid, e.User, at, e.Comment, p.Title, p.Format, Gzip(e.Source), Gzip(e.RawCSS))
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SaveEdit saves an edit in its own transaction.
func (d *DB) SaveEdit(e *Edit) error {
	return d.Tx(func(tx *sql.Tx) error { return Save(tx, e) })
}

// Settings changes access settings without a new revision.
func (d *DB) Settings(id int64, minLevel int, locked bool, kind string) error {
	_, err := d.W.Exec(`UPDATE pages SET min_level=?, locked=?, kind=? WHERE id=?`, minLevel, b2i(locked), kind, id)
	return err
}

func (d *DB) Delete(id int64) error {
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM fts WHERE rowid=?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM pages WHERE id=?`, id)
		return err
	})
}

func (d *DB) Rename(id int64, slug string) error {
	_, err := d.W.Exec(`UPDATE pages SET slug=? WHERE id=?`, slug, id)
	return err
}

type Revision struct {
	Rev     int
	UserID  int64
	User    string
	At      int64
	Comment string
	Title   string
	Format  string
	Source  string
	CSS     string
}

func (d *DB) Revisions(pageID int64) ([]Revision, error) {
	rows, err := d.R.Query(`SELECT rev,coalesce(user_id,0),user_name,at,comment,title,format FROM revisions WHERE page_id=? ORDER BY rev DESC LIMIT 500`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Revision
	for rows.Next() {
		var r Revision
		if err := rows.Scan(&r.Rev, &r.UserID, &r.User, &r.At, &r.Comment, &r.Title, &r.Format); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Revision returns one revision with its source; rev 0 means the latest.
func (d *DB) Revision(pageID int64, rev int) (*Revision, error) {
	q := `SELECT rev,coalesce(user_id,0),user_name,at,comment,title,format,source,css FROM revisions WHERE page_id=? AND rev=?`
	args := []any{pageID, rev}
	if rev == 0 {
		q = `SELECT rev,coalesce(user_id,0),user_name,at,comment,title,format,source,css FROM revisions WHERE page_id=? ORDER BY rev DESC LIMIT 1`
		args = args[:1]
	}
	var r Revision
	var src, css []byte
	err := d.R.QueryRow(q, args...).Scan(&r.Rev, &r.UserID, &r.User, &r.At, &r.Comment, &r.Title, &r.Format, &src, &css)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Source, r.CSS = Gunzip(src), Gunzip(css)
	return &r, nil
}

type Change struct {
	Slug    string
	Title   string
	Rev     int
	User    string
	At      int64
	Comment string
	MinLvl  int
}

// Recent lists local changes (imports excluded), newest first.
func (d *DB) Recent(limit, offset int) ([]Change, error) {
	rows, err := d.R.Query(`SELECT p.slug,p.title,r.rev,r.user_name,r.at,r.comment,p.min_level FROM revisions r JOIN pages p ON p.id=r.page_id
		WHERE r.user_id IS NOT NULL ORDER BY r.at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		rows.Scan(&c.Slug, &c.Title, &c.Rev, &c.User, &c.At, &c.Comment, &c.MinLvl)
		out = append(out, c)
	}
	return out, rows.Err()
}

const rowCols = `slug,kind,title,subtitle,obj_class,author,rating,min_level,coalesce(num,0),created_at,updated_at`

func scanRows(rows *sql.Rows, err error) ([]Row, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Slug, &r.Kind, &r.Title, &r.Subtitle, &r.ObjClass, &r.Author, &r.Rating, &r.MinLevel, &r.Num, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Series lists SCP items of a series in number order.
func (d *DB) Series(series string, level int) ([]Row, error) {
	return scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE kind='scp' AND series=? AND min_level<=? ORDER BY num, slug`, series, level))
}

// List lists pages of a kind. sort is one of top, new, title.
func (d *DB) List(kind, sort string, level, limit, offset int) ([]Row, error) {
	order := "rating DESC"
	switch sort {
	case "new":
		order = "created_at DESC"
	case "title":
		order = "title COLLATE NOCASE"
	case "updated":
		order = "updated_at DESC"
	}
	if kind == "" {
		return scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE min_level<=? ORDER BY `+order+` LIMIT ? OFFSET ?`, level, limit, offset))
	}
	return scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE kind=? AND min_level<=? ORDER BY `+order+` LIMIT ? OFFSET ?`, kind, level, limit, offset))
}

func (d *DB) Count(kind string) int {
	var n int
	if kind == "" {
		d.R.QueryRow(`SELECT count(*) FROM pages WHERE min_level=0`).Scan(&n)
	} else {
		d.R.QueryRow(`SELECT count(*) FROM pages WHERE kind=? AND min_level=0`, kind).Scan(&n)
	}
	return n
}

func (d *DB) Tagged(tag string, level, limit, offset int) ([]Row, int, error) {
	var n int
	d.R.QueryRow(`SELECT count(*) FROM tags WHERE tag=?`, tag).Scan(&n)
	rows, err := scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE id IN (SELECT page_id FROM tags WHERE tag=?) AND min_level<=? ORDER BY rating DESC LIMIT ? OFFSET ?`, tag, level, limit, offset))
	return rows, n, err
}

type TagCount struct {
	Tag string
	N   int
}

func (d *DB) TopTags(limit int) ([]TagCount, error) {
	rows, err := d.R.Query(`SELECT tag, count(*) n FROM tags WHERE tag NOT LIKE '\_%' ESCAPE '\' GROUP BY tag ORDER BY n DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagCount
	for rows.Next() {
		var t TagCount
		rows.Scan(&t.Tag, &t.N)
		out = append(out, t)
	}
	return out, rows.Err()
}

// Search runs a full-text query. Only pages visible at level are returned.
func (d *DB) Search(q string, level, limit, offset int) ([]Row, error) {
	fq := ftsQuery(q)
	if fq == "" {
		return nil, nil
	}
	return scanRowsSnip(d.R.Query(`SELECT p.slug,p.kind,p.title,p.subtitle,p.obj_class,p.author,p.rating,p.min_level,coalesce(p.num,0),p.created_at,p.updated_at
		FROM fts JOIN pages p ON p.id=fts.rowid WHERE fts MATCH ? AND p.min_level<=?
		ORDER BY bm25(fts, 8.0, 1.0) - min(p.rating, 2000)/400.0 LIMIT ? OFFSET ?`, fq, level, limit, offset))
}

func scanRowsSnip(rows *sql.Rows, err error) ([]Row, error) { return scanRows(rows, err) }

// ftsQuery turns user input into a safe FTS5 query: each word is quoted and
// the last one gets a prefix match.
func ftsQuery(q string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		w = strings.Map(func(r rune) rune {
			if r == '"' || r == '*' || r == '^' || r == ':' {
				return -1
			}
			return r
		}, w)
		if w != "" && len(parts) < 12 {
			parts = append(parts, `"`+w+`"`)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	parts[len(parts)-1] += "*"
	return strings.Join(parts, " ")
}

func (d *DB) Random(kind string, level int) string {
	var s string
	q := `SELECT slug FROM pages WHERE min_level<=? AND id >= (abs(random()) % (SELECT max(id) FROM pages))`
	args := []any{level}
	if kind != "" {
		q = `SELECT slug FROM pages WHERE kind=? AND min_level<=? AND id >= (abs(random()) % (SELECT max(id) FROM pages))`
		args = []any{kind, level}
	}
	if d.R.QueryRow(q+` ORDER BY id LIMIT 1`, args...).Scan(&s) != nil {
		d.R.QueryRow(`SELECT slug FROM pages ORDER BY random() LIMIT 1`).Scan(&s)
	}
	return s
}

// Vote records a vote of -1, 0 or +1 and returns the new rating.
func (d *DB) Vote(pageID, userID int64, v int) (int, error) {
	var rating int
	err := d.Tx(func(tx *sql.Tx) error {
		if v == 0 {
			if _, err := tx.Exec(`DELETE FROM votes WHERE page_id=? AND user_id=?`, pageID, userID); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`INSERT INTO votes(page_id,user_id,v) VALUES(?,?,?) ON CONFLICT DO UPDATE SET v=excluded.v`, pageID, userID, v); err != nil {
			return err
		}
		return tx.QueryRow(`UPDATE pages SET rating=base_rating+(SELECT coalesce(sum(v),0) FROM votes WHERE page_id=?) WHERE id=? RETURNING rating`, pageID, pageID).Scan(&rating)
	})
	return rating, err
}

func (d *DB) UserVote(pageID, userID int64) int {
	var v int
	d.R.QueryRow(`SELECT v FROM votes WHERE page_id=? AND user_id=?`, pageID, userID).Scan(&v)
	return v
}

func (d *DB) ByOwner(userID int64, level, limit int) ([]Row, error) {
	return scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE owner_id=? AND min_level<=? ORDER BY created_at DESC LIMIT ?`, userID, level, limit))
}

func (d *DB) ByAuthor(name string, level, limit int) ([]Row, error) {
	return scanRows(d.R.Query(`SELECT `+rowCols+` FROM pages WHERE author=? COLLATE NOCASE AND min_level<=? ORDER BY rating DESC LIMIT ?`, name, level, limit))
}

// SetSubtitles sets article titles (e.g. "The Sculpture") by slug.
func (d *DB) SetSubtitles(m map[string]string) (int, error) {
	n := 0
	err := d.Tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare(`UPDATE pages SET subtitle=? WHERE slug=? AND subtitle<>?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for slug, t := range m {
			res, err := st.Exec(t, slug, t)
			if err != nil {
				return err
			}
			k, _ := res.RowsAffected()
			n += int(k)
		}
		return nil
	})
	return n, err
}

type Stats struct {
	Pages, Items, Tales, Users, Revisions, Votes int
}

func (d *DB) Stats() Stats {
	var s Stats
	d.R.QueryRow(`SELECT (SELECT count(*) FROM pages),(SELECT count(*) FROM pages WHERE kind='scp'),(SELECT count(*) FROM pages WHERE kind='tale'),
		(SELECT count(*) FROM users),(SELECT count(*) FROM revisions WHERE user_id IS NOT NULL),(SELECT count(*) FROM votes)`).
		Scan(&s.Pages, &s.Items, &s.Tales, &s.Users, &s.Revisions, &s.Votes)
	return s
}
