package render

import (
	"regexp"
	"strings"
)

// Root is the selector every author stylesheet is confined to. The page
// element uses `contain: paint`, so even absolutely or fixed positioned
// author content cannot escape over the site interface.
const Root = ".page"

var (
	cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	wdCSSRe      = regexp.MustCompile(`(?is)\[\[module\s+css[^\]]*\]\](.*?)\[\[/module\]\]`)
	idMapRe      = regexp.MustCompile(`#(page-content|main-content|content-wrap|page-title|container|skrollr-body)\b`)
)

// WikidotCSS extracts [[module CSS]] blocks from wikidot source.
func WikidotCSS(src string) string {
	var parts []string
	for _, m := range wdCSSRe.FindAllStringSubmatch(src, -1) {
		parts = append(parts, strings.TrimSpace(m[1]))
	}
	return strings.Join(parts, "\n\n")
}

// ScopeCSS confines an author stylesheet to the page article. Selectors are
// prefixed with Root; html, body and :root map to Root itself, and common
// wikidot ids map to their equivalents here. @import is dropped; @keyframes
// and @font-face are kept unscoped since they cannot select elements.
func ScopeCSS(css string) string {
	css = cssCommentRe.ReplaceAllString(css, "")
	if len(css) > 200_000 {
		css = css[:200_000]
	}
	var b strings.Builder
	scopeRules(css, &b)
	// A style element ends at "</style"; "<" has no meaning in CSS outside
	// strings, where the escape below is equivalent.
	return strings.ReplaceAll(b.String(), "<", `\3c `)
}

func scopeRules(css string, b *strings.Builder) {
	i := 0
	for i < len(css) {
		// prelude runs to '{' or ';'
		j := i
		for j < len(css) && css[j] != '{' && css[j] != ';' && css[j] != '}' {
			if css[j] == '"' || css[j] == '\'' {
				j = skipString(css, j)
				continue
			}
			j++
		}
		prelude := strings.TrimSpace(css[i:min(j, len(css))])
		if j >= len(css) {
			return
		}
		if css[j] == ';' || css[j] == '}' { // statement at-rule or stray brace
			i = j + 1
			continue
		}
		end := matchBrace(css, j)
		block := css[j+1 : end]
		i = end + 1
		low := strings.ToLower(prelude)
		switch {
		case prelude == "":
		case strings.HasPrefix(low, "@media"), strings.HasPrefix(low, "@supports"),
			strings.HasPrefix(low, "@container"), strings.HasPrefix(low, "@layer"):
			b.WriteString(prelude)
			b.WriteString("{")
			scopeRules(block, b)
			b.WriteString("}\n")
		case strings.HasPrefix(low, "@keyframes"), strings.HasPrefix(low, "@-webkit-keyframes"),
			strings.HasPrefix(low, "@font-face"), strings.HasPrefix(low, "@property"):
			b.WriteString(prelude)
			b.WriteString("{")
			b.WriteString(block)
			b.WriteString("}\n")
		case strings.HasPrefix(low, "@"):
			// @import, @page, @namespace and friends are dropped
		default:
			b.WriteString(scopeSelectors(prelude))
			b.WriteString("{")
			b.WriteString(block)
			b.WriteString("}\n")
		}
	}
}

func skipString(s string, i int) int {
	q := s[i]
	i++
	for i < len(s) && s[i] != q {
		if s[i] == '\\' {
			i++
		}
		i++
	}
	return i + 1
}

func matchBrace(s string, i int) int {
	depth := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			i = skipString(s, i) - 1
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s) - 1
}

func splitSelectors(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

var rootRunRe = regexp.MustCompile(`^(?:(?:html|body|:root)\b\s*)+`)
var dupRootRe = regexp.MustCompile("\x00(?:\\s*\x00)+")

func scopeSelectors(prelude string) string {
	sels := splitSelectors(prelude)
	for k, sel := range sels {
		sel = strings.TrimSpace(sel)
		sel = idMapRe.ReplaceAllStringFunc(sel, func(m string) string {
			if m == "#page-title" {
				return "\x00 .page-title"
			}
			return "\x00"
		})
		if m := rootRunRe.FindString(sel); m != "" {
			rest := sel[len(m):]
			if strings.HasSuffix(m, " ") || rest == "" || strings.HasPrefix(rest, "\x00") {
				sel = "\x00 " + rest
			} else {
				sel = "\x00" + rest // body.dark -> .page.dark
			}
		}
		sel = strings.TrimSpace(dupRootRe.ReplaceAllString(sel, "\x00"))
		if strings.Contains(sel, "\x00") {
			sel = strings.ReplaceAll(sel, "\x00", Root)
		} else {
			sel = Root + " " + sel
		}
		sels[k] = sel
	}
	return strings.Join(sels, ",")
}
