// Package importer migrates content from the SCP Wiki.
//
// Bulk content comes from the daily scp-data dump (https://scp-data.tedivm.com),
// which is a crawl of scp-wiki.wikidot.com with rendered HTML, wikidot source,
// tags, ratings and authorship. Article titles ("The Sculpture") are scraped
// from the series index pages on the wiki itself, and single pages can be
// scraped directly.
package importer

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elabbas0/scp/internal/db"
	"github.com/elabbas0/scp/internal/render"
)

const (
	DataBase = "https://scp-data.tedivm.com/data/scp/"
	WikiBase = "https://scp-wiki.wikidot.com/"
	ua       = "scp-wiki-mirror-importer/1.0"
)

type Options struct {
	Sets    []string // items, tales, goi, hubs
	Limit   int      // pages per set, 0 for all
	Cache   string   // download cache directory
	Force   bool     // overwrite pages that were edited locally
	Titles  bool     // scrape article titles from the series pages
	Workers int
}

type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	n, _ := strconv.ParseFloat(s, 64)
	*f = flexInt(n)
	return nil
}

type entry struct {
	Title       string   `json:"title"`
	Link        string   `json:"link"`
	URL         string   `json:"url"`
	Creator     string   `json:"creator"`
	CreatedAt   string   `json:"created_at"`
	Rating      flexInt  `json:"rating"`
	Tags        []string `json:"tags"`
	Series      string   `json:"series"`
	SCPNumber   flexInt  `json:"scp_number"`
	RawContent  string   `json:"raw_content"`
	RawSource   string   `json:"raw_source"`
	ContentFile string   `json:"content_file"`
	History     []struct {
		Date string `json:"date"`
	} `json:"history"`
}

var client = &http.Client{Timeout: 5 * time.Minute}

func get(url string) (*http.Response, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", ua)
	for i := 0; ; i++ {
		resp, err := client.Do(req)
		if err == nil && resp.StatusCode == 200 {
			return resp, nil
		}
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("%s: %s", url, resp.Status)
			if resp.StatusCode == 404 {
				return nil, err
			}
		}
		if i == 3 {
			return nil, err
		}
		time.Sleep(time.Duration(1<<i) * time.Second)
	}
}

// fetchJSON downloads (or reads from cache) and decodes a dump file.
func (o *Options) fetchJSON(rel string, v any) error {
	var r io.Reader
	if o.Cache != "" {
		p := filepath.Join(o.Cache, strings.ReplaceAll(rel, "/", "_"))
		if st, err := os.Stat(p); err != nil || time.Since(st.ModTime()) > 20*time.Hour {
			resp, err := get(DataBase + rel)
			if err != nil {
				return err
			}
			f, err := os.Create(p + ".part")
			if err != nil {
				resp.Body.Close()
				return err
			}
			_, err = io.Copy(f, resp.Body)
			resp.Body.Close()
			f.Close()
			if err != nil {
				return err
			}
			if err := os.Rename(p+".part", p); err != nil {
				return err
			}
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		r = f
	} else {
		resp, err := get(DataBase + rel)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		r = resp.Body
	}
	return json.NewDecoder(r).Decode(v)
}

var setKind = map[string]string{"items": "scp", "tales": "tale", "goi": "goi", "hubs": "hub"}

// Run imports the selected sets into d.
func Run(d *db.DB, o Options) error {
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.Cache != "" {
		if err := os.MkdirAll(o.Cache, 0o755); err != nil {
			return err
		}
	}
	indexes := map[string]map[string]entry{}
	exists, err := d.Slugs()
	if err != nil {
		return err
	}
	for _, set := range o.Sets {
		if setKind[set] == "" {
			return fmt.Errorf("unknown set %q (want items, tales, goi, hubs)", set)
		}
		var idx map[string]entry
		log.Printf("%s: fetching index", set)
		if err := o.fetchJSON(set+"/index.json", &idx); err != nil {
			return err
		}
		indexes[set] = idx
		for _, e := range idx {
			exists[e.Link] = true
		}
	}
	edited := map[string]bool{}
	if !o.Force {
		rows, err := d.R.Query(`SELECT slug FROM pages WHERE local_edits>0`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			edited[s] = true
		}
		rows.Close()
	}
	check := func(s string) bool { return exists[s] }

	for _, set := range o.Sets {
		idx := indexes[set]
		// group by content file so each large file is loaded once
		files := map[string][]string{}
		for k, e := range idx {
			files[e.ContentFile] = append(files[e.ContentFile], k)
		}
		names := make([]string, 0, len(files))
		for f := range files {
			names = append(names, f)
		}
		sort.Strings(names)
		done := 0
		start := time.Now()
		for _, f := range names {
			if o.Limit > 0 && done >= o.Limit {
				break
			}
			content := idx
			if f != "" {
				content = nil
				log.Printf("%s: %s", set, f)
				if err := o.fetchJSON(set+"/"+f, &content); err != nil {
					return err
				}
			}
			keys := files[f]
			sort.Strings(keys)
			var batch []entry
			for _, k := range keys {
				if o.Limit > 0 && done+len(batch) >= o.Limit {
					break
				}
				e, ok := content[k]
				if !ok || e.RawContent == "" || edited[e.Link] {
					continue
				}
				if e.Link == "" {
					e.Link = render.Slug(k)
				}
				batch = append(batch, e)
			}
			n, err := importBatch(d, set, batch, check, o.Workers)
			if err != nil {
				return err
			}
			done += n
		}
		log.Printf("%s: %d pages in %s", set, done, time.Since(start).Round(time.Second))
	}
	if o.Titles {
		if err := Titles(d); err != nil {
			log.Printf("titles: %v", err)
		}
	}
	return nil
}

var titleSuffix = regexp.MustCompile(`\s+-\s+SCP Foundation$`)

func pageFromEntry(set string, e entry, check render.LinkCheck) (*db.Edit, error) {
	kind := setKind[set]
	p := &db.Page{
		Slug:       e.Link,
		Kind:       kind,
		Title:      strings.TrimSpace(titleSuffix.ReplaceAllString(e.Title, "")),
		Format:     "html",
		Author:     e.Creator,
		Origin:     e.URL,
		BaseRating: int(e.Rating),
		Tags:       cleanTags(e.Tags),
	}
	if p.Title == "" {
		p.Title = e.Link
	}
	if kind == "scp" {
		p.Series = strings.TrimPrefix(e.Series, "series-")
		p.Num = int64(e.SCPNumber)
	}
	if t, err := time.Parse("2006-01-02T15:04:05", e.CreatedAt); err == nil {
		p.CreatedAt = t.Unix()
	}
	p.UpdatedAt = p.CreatedAt
	if n := len(e.History); n > 0 {
		for _, h := range e.History {
			if t, err := time.Parse("2006-01-02T15:04:05", h.Date); err == nil && t.Unix() > p.UpdatedAt {
				p.UpdatedAt = t.Unix()
			}
		}
	}
	res := render.Legacy(e.RawContent, render.Meta{}, check)
	p.HTML, p.Meta = res.HTML, res.Meta
	p.ObjClass = res.Meta.Class
	if kind != "scp" {
		p.Meta.Item, p.Meta.Class = "", ""
		p.ObjClass = ""
	}
	raw := render.WikidotCSS(e.RawSource)
	p.CSS = render.ScopeCSS(raw)
	return &db.Edit{
		Page:    p,
		Source:  p.HTML,
		RawCSS:  raw,
		Text:    res.Text,
		User:    "SCP Wiki import",
		Comment: "Imported from " + e.URL,
		Import:  true,
	}, nil
}

func cleanTags(t []string) []string {
	out := make([]string, 0, len(t))
	for _, x := range t {
		x = strings.TrimSpace(strings.ToLower(x))
		if x != "" && !strings.ContainsAny(x, " \t") {
			out = append(out, x)
		}
	}
	return out
}

func importBatch(d *db.DB, set string, batch []entry, check render.LinkCheck, workers int) (int, error) {
	edits := make([]*db.Edit, len(batch))
	var wg sync.WaitGroup
	ch := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range ch {
				ed, err := pageFromEntry(set, batch[i], check)
				if err != nil {
					log.Printf("%s: %v", batch[i].Link, err)
					continue
				}
				edits[i] = ed
			}
		}()
	}
	for i := range batch {
		ch <- i
	}
	close(ch)
	wg.Wait()

	n := 0
	for i := 0; i < len(edits); i += 250 {
		chunk := edits[i:min(i+250, len(edits))]
		err := d.Tx(func(tx *sql.Tx) error {
			for _, e := range chunk {
				if e == nil {
					continue
				}
				if err := db.Save(tx, e); err != nil {
					return fmt.Errorf("%s: %w", e.Page.Slug, err)
				}
				n++
			}
			return nil
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

var (
	seriesItemRe = regexp.MustCompile(`(?s)<li>\s*<a href="/([a-z0-9-]+)"[^>]*>[^<]*</a>\s*-\s*(.*?)</li>`)
	tagRe        = regexp.MustCompile(`<[^>]+>`)
)

// SeriesPages are the wiki pages listing item titles.
var SeriesPages = []string{"scp-series", "scp-series-2", "scp-series-3", "scp-series-4", "scp-series-5",
	"scp-series-6", "scp-series-7", "scp-series-8", "scp-series-9", "scp-series-10",
	"joke-scps", "scp-ex", "archived-scps", "scp-international"}

// Titles scrapes article titles from the series pages and stores them.
func Titles(d *db.DB) error {
	m := map[string]string{}
	for _, p := range SeriesPages {
		resp, err := get(WikiBase + p)
		if err != nil {
			log.Printf("titles: %v", err)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		for _, mm := range seriesItemRe.FindAllStringSubmatch(string(b), -1) {
			t := strings.TrimSpace(htmlText(mm[2]))
			if t != "" && len(t) < 300 && !strings.HasPrefix(t, "[ACCESS DENIED]") {
				m[mm[1]] = t
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	n, err := d.SetSubtitles(m)
	log.Printf("titles: %d scraped, %d updated", len(m), n)
	return err
}

func htmlText(s string) string {
	return render.PlainText(tagRe.ReplaceAllString(s, ""))
}

var (
	pageTitleRe = regexp.MustCompile(`(?s)<div id="page-title">(.*?)</div>`)
	pageTagsRe  = regexp.MustCompile(`(?s)<div class="page-tags">(.*?)</div>`)
	tagLinkRe   = regexp.MustCompile(`<a [^>]*>([^<]+)</a>`)
)

// Page scrapes a single page from the wiki and saves it.
func Page(d *db.DB, slug string, kind string, force bool) error {
	slug = render.Slug(slug)
	if p, err := d.Page(slug); err == nil && p.LocalEdits > 0 && !force {
		return fmt.Errorf("%s has local edits; use -force to overwrite", slug)
	}
	resp, err := get(WikiBase + slug)
	if err != nil {
		return err
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	src := string(b)
	e := entry{Link: slug, URL: WikiBase + slug, RawContent: src, CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05")}
	if m := pageTitleRe.FindStringSubmatch(src); m != nil {
		e.Title = htmlText(m[1])
	}
	if m := pageTagsRe.FindStringSubmatch(src); m != nil {
		for _, t := range tagLinkRe.FindAllStringSubmatch(m[1], -1) {
			e.Tags = append(e.Tags, t[1])
		}
	}
	if kind == "" {
		kind = "page"
		for _, t := range e.Tags {
			switch t {
			case "scp":
				kind = "scp"
			case "tale":
				kind = "tale"
			case "hub":
				kind = "hub"
			case "goi-format":
				kind = "goi"
			}
		}
	}
	set := "items"
	for s, k := range setKind {
		if k == kind {
			set = s
		}
	}
	exists, _ := d.Slugs()
	ed, err := pageFromEntry(set, e, func(s string) bool { return exists[s] })
	if err != nil {
		return err
	}
	ed.Page.Kind = kind
	if kind == "scp" {
		if n, err := strconv.Atoi(strings.TrimPrefix(slug, "scp-")); err == nil {
			ed.Page.Num = int64(n)
			ed.Page.Series = seriesOf(n)
		}
	}
	return d.SaveEdit(ed)
}

func seriesOf(n int) string {
	if n < 1000 {
		return "1"
	}
	return strconv.Itoa(n/1000 + 1)
}
