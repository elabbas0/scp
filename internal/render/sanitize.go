package render

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	xhtml "golang.org/x/net/html"
)

var policy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class").Globally()
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^[a-zA-Z][\w:.-]{0,80}$`)).Globally()
	p.AllowAttrs("title", "lang", "dir").Globally()
	p.AllowElements("details", "summary", "figure", "figcaption", "section", "header", "footer",
		"aside", "mark", "s", "u", "small", "big", "center", "font", "abbr", "kbd", "samp", "var", "wbr", "hr", "tt")
	p.AllowAttrs("open").OnElements("details")
	p.AllowAttrs("color", "face", "size").OnElements("font")
	p.AllowAttrs("loading", "decoding", "width", "height").OnElements("img")
	p.AllowAttrs("colspan", "rowspan", "align", "valign", "width").OnElements("td", "th")
	p.AllowAttrs("align").OnElements("p", "div", "table", "tr", "h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowAttrs("start", "type", "reversed").OnElements("ol")
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireNoFollowOnLinks(false)
	p.RequireNoFollowOnFullyQualifiedLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(false)
	safe := func(v string) bool {
		l := strings.ToLower(v)
		return !strings.Contains(l, "expression") && !strings.Contains(l, "javascript:") &&
			!strings.Contains(l, "fixed") && !strings.Contains(l, "@import")
	}
	p.AllowStyles(
		"color", "background", "background-color", "background-image", "background-position",
		"background-repeat", "background-size", "border", "border-top", "border-right", "border-bottom",
		"border-left", "border-color", "border-style", "border-width", "border-radius", "border-collapse",
		"box-shadow", "text-shadow", "text-align", "text-decoration", "text-transform", "text-indent",
		"font", "font-family", "font-size", "font-style", "font-weight", "font-variant", "letter-spacing",
		"line-height", "word-spacing", "white-space", "vertical-align", "display", "float", "clear",
		"width", "max-width", "min-width", "height", "max-height", "min-height", "margin", "margin-top",
		"margin-right", "margin-bottom", "margin-left", "padding", "padding-top", "padding-right",
		"padding-bottom", "padding-left", "opacity", "overflow", "list-style", "list-style-type",
		"position", "top", "right", "bottom", "left", "z-index", "transform", "filter", "columns",
		"column-count", "gap", "flex", "flex-direction", "flex-wrap", "justify-content", "align-items",
		"grid-template-columns", "outline", "cursor", "visibility", "--_image-block-width",
	).MatchingHandler(safe).Globally()
	return p
}()

func sanitize(s string) string { return policy.Sanitize(s) }

var (
	wikiLinkRe = regexp.MustCompile(`\[\[\[?([^\[\]|]{1,120})(?:\|([^\[\]]{1,200}))?\]?\]\]`)
	inlineClr  = regexp.MustCompile(`\{\{L([1-5]):([^{}]{1,400})\}\}`)
	expRe      = regexp.MustCompile(`\[(?:DATA EXPUNGED|REDACTED|DATA REDACTED|EXPUNGED|ДАННЫЕ УДАЛЕНЫ)\]|█{2,}`)
	slugBad    = regexp.MustCompile(`[^a-z0-9:_-]+`)
)

// Slug normalises a page name the way wikidot does ("SCP 173" -> "scp-173").
func Slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugBad.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-:")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// textPass applies text-level syntax to already sanitised HTML:
// [[wiki links]], {{L4:inline clearance}}, and styling of redaction marks.
// Text inside code, pre and links is left alone.
func textPass(s string, exists LinkCheck) string {
	if !strings.Contains(s, "[") && !strings.Contains(s, "{{") && !strings.Contains(s, "█") {
		return s
	}
	z := xhtml.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	b.Grow(len(s) + 256)
	raw := 0
	for {
		tt := z.Next()
		switch tt {
		case xhtml.ErrorToken:
			return b.String()
		case xhtml.StartTagToken, xhtml.EndTagToken:
			n, _ := z.TagName()
			switch string(n) {
			case "code", "pre", "a", "kbd", "samp":
				if tt == xhtml.StartTagToken {
					raw++
				} else if raw > 0 {
					raw--
				}
			}
			b.Write(z.Raw())
		case xhtml.TextToken:
			t := html.UnescapeString(string(z.Raw()))
			if raw > 0 {
				b.WriteString(html.EscapeString(t))
				continue
			}
			b.WriteString(transformText(t, exists))
		default:
			b.Write(z.Raw())
		}
	}
}

func transformText(t string, exists LinkCheck) string {
	if !strings.ContainsAny(t, "[{█") {
		return html.EscapeString(t)
	}
	type span struct {
		a, b int
		out  string
	}
	var spans []span
	for _, m := range inlineClr.FindAllStringSubmatchIndex(t, -1) {
		n, _ := strconv.Atoi(t[m[2]:m[3]])
		spans = append(spans, span{m[0], m[1], "<!--clr:" + strconv.Itoa(n) + ":i--><span class=\"cleared\">" + html.EscapeString(t[m[4]:m[5]]) + "</span>" + clrClose})
	}
	for _, m := range wikiLinkRe.FindAllStringSubmatchIndex(t, -1) {
		target := strings.TrimSpace(t[m[2]:m[3]])
		label := target
		if m[4] >= 0 {
			label = strings.TrimSpace(t[m[4]:m[5]])
		}
		slug := Slug(strings.TrimPrefix(target, "/"))
		if slug == "" {
			continue
		}
		cls := "wl"
		if exists != nil && !exists(slug) {
			cls = "wl new"
		}
		spans = append(spans, span{m[0], m[1], `<a class="` + cls + `" href="/` + slug + `">` + html.EscapeString(label) + `</a>`})
	}
	for _, m := range expRe.FindAllStringIndex(t, -1) {
		cls := "xp"
		if strings.HasPrefix(t[m[0]:], "█") {
			cls = "blk"
		}
		spans = append(spans, span{m[0], m[1], `<span class="` + cls + `">` + html.EscapeString(t[m[0]:m[1]]) + `</span>`})
	}
	if len(spans) == 0 {
		return html.EscapeString(t)
	}
	// sort by start, drop overlaps
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && spans[j].a < spans[j-1].a; j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.a < pos {
			continue
		}
		b.WriteString(html.EscapeString(t[pos:sp.a]))
		b.WriteString(sp.out)
		pos = sp.b
	}
	b.WriteString(html.EscapeString(t[pos:]))
	return b.String()
}
