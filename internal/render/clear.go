package render

import (
	"fmt"
	"hash/fnv"
	"html"
	"math"
	"strings"

	xhtml "golang.org/x/net/html"
)

const (
	clrOpen  = "<!--clr:"
	clrClose = "<!--/clr-->"
)

// Clear resolves restricted sections for a viewer at the given level:
// sections the viewer is cleared for are kept, the rest are replaced by a
// redaction notice. Restricted text never leaves the server otherwise.
// A negative level removes every restricted section outright.
func Clear(s string, level int) string {
	if !strings.Contains(s, clrOpen) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for {
		i := strings.Index(s, clrOpen)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		e := strings.Index(s[i:], "-->")
		if e < 0 {
			return b.String()
		}
		hdr := s[i+len(clrOpen) : i+e] // "4:b"
		n, kind := 5, byte('b')
		if len(hdr) >= 3 {
			n, kind = int(hdr[0]-'0'), hdr[2]
		}
		rest := s[i+e+3:]
		depth, j := 1, 0
		for {
			o := strings.Index(rest[j:], clrOpen)
			c := strings.Index(rest[j:], clrClose)
			if c < 0 {
				j = len(rest)
				break
			}
			if o >= 0 && o < c {
				depth++
				j += o + len(clrOpen)
				continue
			}
			depth--
			if depth == 0 {
				j += c
				break
			}
			j += c + len(clrClose)
		}
		inner := rest[:j]
		if j+len(clrClose) <= len(rest) {
			s = rest[j+len(clrClose):]
		} else {
			s = ""
		}
		if level < 0 {
			continue
		}
		if level >= n {
			b.WriteString(Clear(inner, level))
		} else {
			b.WriteString(denied(n, kind, inner))
		}
	}
}

func denied(n int, kind byte, inner string) string {
	words := len(strings.Fields(PlainText(inner)))
	if kind == 'i' {
		w := clamp(words*6, 4, 40)
		return fmt.Sprintf(`<span class="bar" style="width:%dch" title="Level %d clearance required" role="img" aria-label="Redacted, level %d clearance required"></span>`, w, n, n)
	}
	head := fmt.Sprintf("Level %d · %s", n, LevelName(n))
	msg := fmt.Sprintf("This section requires Level %d (%s) clearance. %d words withheld.", n, LevelName(n), words)
	cls := "clr denied"
	if kind == 'o' {
		head, cls = "O5 Command · Eyes only", "clr o5 denied"
		msg = fmt.Sprintf("This section is restricted to members of the O5 Council. %d words withheld.", words)
	}
	lines := clamp(words/40, 2, 6)
	var bars strings.Builder
	h := fnv.New32a()
	h.Write([]byte(inner))
	seed := h.Sum32()
	for i := 0; i < lines; i++ {
		seed = seed*1664525 + 1013904223
		w := 55 + int(seed>>24)%45
		if i == lines-1 {
			w = 20 + int(seed>>25)%40
		}
		fmt.Fprintf(&bars, `<span style="width:%d%%"></span>`, w)
	}
	return fmt.Sprintf(`<section class="%s" data-level="%d"><header class="clr-head">%s</header><div class="clr-bars" aria-hidden="true">%s</div><p class="clr-msg">%s</p></section>`,
		cls, n, head, bars.String(), msg)
}

// PlainText strips markup, for search indexing and word counts.
func PlainText(s string) string {
	z := xhtml.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return strings.Join(strings.Fields(b.String()), " ")
		case xhtml.StartTagToken:
			n, _ := z.TagName()
			switch string(n) {
			case "script", "style":
				skip++
			case "p", "div", "li", "br", "tr", "td", "th", "h1", "h2", "h3", "h4", "h5", "h6", "section", "details", "summary", "blockquote":
				b.WriteByte(' ')
			}
		case xhtml.EndTagToken:
			n, _ := z.TagName()
			if s := string(n); (s == "script" || s == "style") && skip > 0 {
				skip--
			}
		case xhtml.TextToken:
			if skip == 0 {
				b.WriteString(html.UnescapeString(string(z.Raw())))
			}
		}
	}
}

// Agent draws a deterministic "memetic kill agent" glyph for a seed.
// It is static apart from an optional slow rotation (disabled under
// prefers-reduced-motion) and never flashes.
func Agent(seed string, size int) string {
	h := fnv.New64a()
	h.Write([]byte(seed))
	x := h.Sum64() | 1
	rnd := func() float64 {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		return float64(x%10000) / 10000
	}
	sides := 3 + int(rnd()*5)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="agent" viewBox="-100 -100 200 200" width="%d" height="%d" aria-hidden="true" focusable="false"><g class="agent-a">`, size, size)
	for i := 0; i < 8; i++ {
		r := 96 - float64(i)*11
		rot := rnd() * math.Pi
		b.WriteString(`<polygon points="`)
		for k := 0; k < sides; k++ {
			a := rot + float64(k)*2*math.Pi/float64(sides)
			fmt.Fprintf(&b, "%.1f,%.1f ", r*math.Cos(a), r*math.Sin(a))
		}
		w := 0.6 + float64(i%3)*0.7
		fmt.Fprintf(&b, `" fill="none" stroke="currentColor" stroke-width="%.1f"/>`, w)
	}
	b.WriteString(`</g><g class="agent-b">`)
	spokes := sides * 4
	for k := 0; k < spokes; k++ {
		a := float64(k) * 2 * math.Pi / float64(spokes)
		r1 := 18 + rnd()*20
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="currentColor" stroke-width=".8"/>`,
			r1*math.Cos(a), r1*math.Sin(a), 99*math.Cos(a), 99*math.Sin(a))
	}
	b.WriteString(`</g><circle r="14" fill="currentColor"/><circle r="6" fill="var(--bg,#fff)"/></svg>`)
	return b.String()
}
