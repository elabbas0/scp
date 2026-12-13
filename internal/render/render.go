// Package render turns page sources into stored HTML.
//
// Two source formats exist:
//
//   - "md":   SCP-flavoured Markdown (front matter, ::: containers, wiki links,
//     inline clearance bars). This is what writers use for new pages.
//   - "html": legacy HTML imported from the SCP Wiki. It is cleaned up
//     (wikidot widgets turned into native elements) and sanitised.
//
// Rendering happens once, on save. Clearance-restricted sections are stored
// between sentinel comments and resolved per viewer by Clear, which is a
// plain string scan and costs next to nothing at request time.
package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	ghtml "github.com/yuin/goldmark/renderer/html"
)

// Meta is page metadata shown in the classification header.
type Meta struct {
	Item       string `json:"item,omitempty"`
	Class      string `json:"class,omitempty"`
	Secondary  string `json:"secondary,omitempty"`
	Disruption string `json:"disruption,omitempty"`
	Risk       string `json:"risk,omitempty"`
	Clearance  int    `json:"clearance,omitempty"`
	Memetic    bool   `json:"memetic,omitempty"`
	// MaxLevel is the highest clearance level used by any restricted section;
	// source and history are hidden from viewers below it.
	MaxLevel int `json:"max_level,omitempty"`
}

func (m Meta) JSON() string {
	b, _ := json.Marshal(m)
	return string(b)
}

func ParseMeta(s string) Meta {
	var m Meta
	_ = json.Unmarshal([]byte(s), &m)
	return m
}

// Result is the output of rendering a page.
type Result struct {
	HTML string
	Meta Meta
	Text string // plain text for the search index, restricted sections removed
}

// LinkCheck reports whether a page exists; used to mark missing wiki links.
type LinkCheck func(slug string) bool

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.Typographer),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	goldmark.WithRendererOptions(ghtml.WithUnsafe()), // sanitised afterwards
)

// Markdown renders SCP-flavoured Markdown.
func Markdown(src string, exists LinkCheck) Result {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	meta, body := frontMatter(src)
	r := &mdRenderer{exists: exists}
	out := r.blocks(strings.Split(body, "\n"))
	out = r.finish(out)
	meta.MaxLevel = maxLevel(out)
	return Result{HTML: out, Meta: meta, Text: PlainText(Clear(out, -1))}
}

// Legacy renders imported wikidot HTML. Meta found in the page (ACS bar,
// "Object Class:" lines) is merged into base.
func Legacy(src string, base Meta, exists LinkCheck) Result {
	body, found := convertWikidot(src)
	if found.Item != "" {
		base.Item = found.Item
	}
	if found.Class != "" {
		base.Class = found.Class
	}
	if found.Secondary != "" {
		base.Secondary = found.Secondary
	}
	if found.Disruption != "" {
		base.Disruption = found.Disruption
	}
	if found.Risk != "" {
		base.Risk = found.Risk
	}
	if found.Clearance != 0 {
		base.Clearance = found.Clearance
	}
	out := textPass(sanitize(body), exists)
	base.MaxLevel = maxLevel(out)
	return Result{HTML: out, Meta: base, Text: PlainText(Clear(out, -1))}
}

type mdRenderer struct {
	exists LinkCheck
}

func (r *mdRenderer) finish(s string) string { return s }

var (
	openRe  = regexp.MustCompile(`^\s{0,3}:::\s*([a-zA-Z][\w-]*)\s*(.*?)\s*$`)
	closeRe = regexp.MustCompile(`^\s{0,3}:::\s*$`)
	fenceRe = regexp.MustCompile("^\\s{0,3}(```|~~~)")
)

// blocks renders lines as one Markdown document, with each ::: container
// swapped for a placeholder paragraph and rendered separately. Rendering the
// document whole keeps footnotes and reference links working across
// containers.
func (r *mdRenderer) blocks(lines []string) string {
	var doc []string
	var parts []string
	fence := ""
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		if m := fenceRe.FindStringSubmatch(ln); m != nil {
			if fence == "" {
				fence = m[1]
			} else if m[1] == fence {
				fence = ""
			}
			doc = append(doc, ln)
			continue
		}
		m := openRe.FindStringSubmatch(ln)
		if fence != "" || m == nil {
			doc = append(doc, ln)
			continue
		}
		depth, j, inner := 1, i+1, []string{}
		innerFence := ""
		for ; j < len(lines); j++ {
			l := lines[j]
			if f := fenceRe.FindStringSubmatch(l); f != nil {
				if innerFence == "" {
					innerFence = f[1]
				} else if f[1] == innerFence {
					innerFence = ""
				}
			} else if innerFence == "" {
				if openRe.MatchString(l) {
					depth++
				} else if closeRe.MatchString(l) {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			inner = append(inner, l)
		}
		doc = append(doc, "", fmt.Sprintf("SCPBLOCK%dX", len(parts)), "")
		parts = append(parts, r.container(strings.ToLower(m[1]), m[2], inner))
		i = j
	}
	out := r.markdown(strings.Join(doc, "\n"))
	for k, h := range parts {
		ph := fmt.Sprintf("SCPBLOCK%dX", k)
		if strings.Contains(out, "<p>"+ph+"</p>") {
			out = strings.Replace(out, "<p>"+ph+"</p>", h, 1)
		} else {
			out = strings.Replace(out, ph, h, 1)
		}
	}
	return out
}

func (r *mdRenderer) markdown(src string) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return "<p>" + html.EscapeString(src) + "</p>"
	}
	return textPass(sanitize(buf.String()), r.exists)
}

var classRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func cleanClasses(s string) string {
	var cs []string
	for _, f := range strings.Fields(s) {
		f = classRe.ReplaceAllString(f, "")
		if f != "" && len(cs) < 8 {
			cs = append(cs, f)
		}
	}
	return strings.Join(cs, " ")
}

func (r *mdRenderer) container(kind, arg string, inner []string) string {
	esc := html.EscapeString
	switch kind {
	case "collapsible", "fold":
		show, _, _ := strings.Cut(arg, "|")
		show = strings.TrimSpace(show)
		if show == "" {
			show = "Show more"
		}
		return `<details class="fold"><summary>` + esc(show) + `</summary><div class="fold-body">` + r.blocks(inner) + `</div></details>`
	case "clearance", "level":
		n, _ := strconv.Atoi(strings.Fields(arg + " 3")[0])
		n = clamp(n, 1, 5)
		return Restricted(n, false, r.blocks(inner))
	case "o5":
		return Restricted(5, true, r.blocks(inner))
	case "memetic":
		return Memetic(arg, r.blocks(inner))
	case "document", "doc", "log":
		h := ""
		if arg != "" {
			h = `<div class="doc-head">` + esc(arg) + `</div>`
		}
		return `<div class="doc">` + h + `<div class="doc-body">` + r.blocks(inner) + `</div></div>`
	case "notice", "warning":
		c := "notice"
		if kind == "warning" {
			c += " warn"
		}
		h := ""
		if arg != "" {
			h = `<p class="notice-head">` + esc(arg) + `</p>`
		}
		return `<div class="` + c + `">` + h + r.blocks(inner) + `</div>`
	case "tabs":
		return `<div class="tabs" data-tabs>` + r.blocks(inner) + `</div>`
	case "tab":
		return `<section class="tab-panel"><h4 class="tab-label">` + esc(arg) + `</h4>` + r.blocks(inner) + `</section>`
	case "figure", "image":
		f := strings.Fields(arg)
		align, style := "right", ""
		for _, a := range f {
			switch a {
			case "left", "right", "center":
				align = a
			default:
				if w, err := strconv.Atoi(strings.TrimSuffix(a, "px")); err == nil && w > 40 && w < 2000 {
					style = fmt.Sprintf(` style="width:%dpx"`, w)
				}
			}
		}
		return `<figure class="fig ` + align + `"` + style + `>` + r.blocks(inner) + `</figure>`
	case "center", "right":
		return `<div class="` + kind + `">` + r.blocks(inner) + `</div>`
	case "div":
		return `<div class="` + cleanClasses(arg) + `">` + r.blocks(inner) + `</div>`
	case "quote":
		return `<div class="blockquote">` + r.blocks(inner) + `</div>`
	}
	return `<div class="` + cleanClasses(kind+" "+arg) + `">` + r.blocks(inner) + `</div>`
}

func clamp(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

var levelNames = [...]string{"Unrestricted", "Confidential", "Restricted", "Secret", "Top Secret", "Thaumiel"}

// LevelName returns the Foundation designation of a clearance level.
func LevelName(n int) string {
	if n < 0 || n >= len(levelNames) {
		return ""
	}
	return levelNames[n]
}

// Restricted wraps body so that only viewers at level n or above see it.
func Restricted(n int, o5 bool, body string) string {
	kind, head := "b", fmt.Sprintf("Level %d · %s", n, LevelName(n))
	cls := "clr"
	if o5 {
		kind, head, cls = "o", "O5 Command · Eyes only", "clr o5"
	}
	return fmt.Sprintf(`<!--clr:%d:%s--><section class="%s" data-level="%d"><header class="clr-head">%s</header>%s</section><!--/clr-->`,
		n, kind, cls, n, head, body)
}

// Memetic wraps body behind a kill-agent gate the reader must acknowledge.
func Memetic(title, body string) string {
	if title == "" {
		title = "Memetic kill agent"
	}
	return `<div class="memetic" data-memetic><div class="memetic-gate">` + Agent(title, 220) +
		`<div><p class="memetic-title">` + html.EscapeString(title) + `</p>` +
		`<p>The following section is protected by a visual memetic kill agent. Personnel without current inoculation will experience fatal cardiac arrest within thirty seconds of exposure.</p>` +
		`<button type="button" class="btn" data-inoculate>I have been inoculated</button></div></div>` +
		`<div class="memetic-body">` + body + `</div></div>`
}

var frontRe = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n?`)

func frontMatter(src string) (Meta, string) {
	var m Meta
	loc := frontRe.FindStringSubmatchIndex(src)
	if loc == nil {
		return m, src
	}
	for _, ln := range strings.Split(src[loc[2]:loc[3]], "\n") {
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "item":
			m.Item = v
		case "class", "object class", "containment":
			m.Class = v
		case "secondary":
			m.Secondary = v
		case "disruption":
			m.Disruption = v
		case "risk":
			m.Risk = v
		case "clearance":
			n, _ := strconv.Atoi(v)
			m.Clearance = clamp(n, 0, 5)
		case "memetic":
			m.Memetic = v == "true" || v == "yes" || v == "1"
		}
	}
	return m, src[loc[1]:]
}

// FrontMatter exposes the metadata of a Markdown source without rendering it.
func FrontMatter(src string) Meta {
	m, _ := frontMatter(strings.ReplaceAll(src, "\r\n", "\n"))
	return m
}

var maxRe = regexp.MustCompile(`<!--clr:(\d)`)

func maxLevel(s string) int {
	n := 0
	for _, m := range maxRe.FindAllStringSubmatch(s, -1) {
		if v := int(m[1][0] - '0'); v > n {
			n = v
		}
	}
	return n
}
