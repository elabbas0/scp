package web

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/elabbas0/scp/internal/db"
)

type client struct {
	t    *testing.T
	base string
	c    *http.Client
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) get(path string) (int, string) {
	resp, err := c.c.Get(c.base + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (c *client) post(path string, form url.Values) (int, string) {
	resp, err := c.c.PostForm(c.base+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (c *client) register(name string) {
	code, body := c.post("/_/register", url.Values{"name": {name}, "password": {"a long passphrase"}, "password2": {"a long passphrase"}, "nda": {"on"}})
	if code != http.StatusSeeOther {
		c.t.Fatalf("register %s: %d %s", name, code, body)
	}
}

func TestWiki(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	o5 := newClient(t, ts.URL)
	o5.register("director")
	if code, body := o5.get("/_/account"); code != 200 || !strings.Contains(body, "Level 5") {
		t.Fatalf("first user should be level 5: %d", code)
	}

	src := "---\nitem: SCP-9001\nclass: Keter\n---\nPublic text.\n\n:::clearance 3\nSecret custodian Marsh.\n:::\n"
	code, _ := o5.post("/scp-9001/edit", url.Values{"title": {"SCP-9001"}, "kind": {"scp"}, "source": {src}, "css": {"body{color:red}"}, "action": {"save"}})
	if code != http.StatusSeeOther {
		t.Fatalf("create page: %d", code)
	}

	anon := newClient(t, ts.URL)
	code, body := anon.get("/scp-9001")
	if code != 200 || !strings.Contains(body, "Public text.") || strings.Contains(body, "Marsh") {
		t.Fatalf("anonymous view: %d, leaks=%v", code, strings.Contains(body, "Marsh"))
	}
	if !strings.Contains(body, ".page{color:red}") {
		t.Errorf("page CSS not scoped/served")
	}
	if code, _ := anon.get("/scp-9001/source"); code != 403 {
		t.Errorf("anonymous source should be 403, got %d", code)
	}
	if code, body := o5.get("/scp-9001"); !strings.Contains(body, "Marsh") {
		t.Errorf("O5 should see restricted text (%d)", code)
	}

	// search must not reveal restricted text
	if _, body := anon.get("/_/search?q=Marsh"); strings.Contains(body, "/scp-9001") {
		t.Errorf("search leaks restricted section")
	}
	if code, _ := anon.get("/_/search?q=9001"); code != http.StatusFound {
		t.Errorf("number search should redirect, got %d", code)
	}

	// a new account is level 1: sandbox only
	rookie := newClient(t, ts.URL)
	rookie.register("rookie")
	if code, _ := rookie.post("/scp-9002/edit", url.Values{"title": {"x"}, "source": {"x"}, "action": {"save"}}); code != 403 {
		t.Errorf("level 1 created a main page: %d", code)
	}
	if code, _ := rookie.post("/sandbox:draft/edit", url.Values{"title": {"Draft"}, "source": {"hello"}, "action": {"save"}}); code != http.StatusSeeOther {
		t.Errorf("level 1 sandbox create: %d", code)
	}
	if code, _ := rookie.post("/scp-9001/edit", url.Values{"title": {"x"}, "source": {"vandal"}, "action": {"save"}}); code != 403 {
		t.Errorf("level 1 edited someone's page: %d", code)
	}
	if code, body := rookie.post("/scp-9001/vote", url.Values{"v": {"1"}}); code != http.StatusSeeOther {
		t.Errorf("vote: %d %s", code, body)
	}
	if p, _ := d.Page("scp-9001"); p.Rating != 1 {
		t.Errorf("rating = %d, want 1", p.Rating)
	}

	// hidden pages
	if code, _ := o5.post("/scp-9001/settings", url.Values{"min_level": {"4"}, "kind": {"scp"}}); code != http.StatusSeeOther {
		t.Fatalf("settings: %d", code)
	}
	if code, body := anon.get("/scp-9001"); code != 403 || strings.Contains(body, "Public text") {
		t.Errorf("hidden page served to visitor: %d", code)
	}
	if _, body := anon.get("/_/series/10"); strings.Contains(body, "scp-9001") {
		t.Errorf("hidden page listed in series")
	}

	// O5 terminal
	if code, _ := rookie.get("/_/o5"); code != 403 {
		t.Errorf("rookie reached the O5 terminal: %d", code)
	}
	ru, _ := d.UserByName("rookie")
	if code, _ := rookie.post("/_/o5/user", url.Values{"id": {itoa(ru.ID)}, "level": {"5"}}); code != 403 {
		t.Errorf("rookie promoted self: %d", code)
	}
	if code, _ := o5.post("/_/o5/user", url.Values{"id": {itoa(ru.ID)}, "level": {"3"}}); code != http.StatusSeeOther {
		t.Errorf("promote: %d", code)
	}
	if u, _ := d.UserByName("rookie"); u.Level != 3 {
		t.Errorf("rookie level = %d", u.Level)
	}

	// cross-site form posts are refused
	req, _ := http.NewRequest("POST", ts.URL+"/scp-9001/vote", strings.NewReader("v=-1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := rookie.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("cross-site POST status %d, want 403", resp.StatusCode)
	}

	if code, _ := anon.get("/no-such-page"); code != 404 {
		t.Errorf("missing page: %d", code)
	}
	if code, _ := anon.get("/"); code != 200 {
		t.Errorf("home: %d", code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
