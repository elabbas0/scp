package render

import (
	"regexp"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	wikiHostRe = regexp.MustCompile(`^https?://(?:www\.)?(?:scp-wiki\.wikidot\.com|scpwiki\.com|scp-wiki\.net)(/[^#?]*)?(#.*)?$`)
	scrollRe   = regexp.MustCompile(`scrollToReference\('([\w-]+)'\)`)
	itemLineRe = regexp.MustCompile(`^\s*Item\s*#?\s*:\s*(SCP-[\w-]+)`)
	classRe2   = regexp.MustCompile(`^\s*(?:Object|Containment)\s+Class\s*:\s*([A-Za-z][A-Za-z -]{1,30})`)
	clearRe    = regexp.MustCompile(`\bclear-(\d)\b`)
)

func hasClass(n *xhtml.Node, c string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, f := range strings.Fields(a.Val) {
				if f == c {
					return true
				}
			}
		}
	}
	return false
}

func attr(n *xhtml.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *xhtml.Node, k, v string) {
	for i, a := range n.Attr {
		if a.Key == k {
			n.Attr[i].Val = v
			return
		}
	}
	n.Attr = append(n.Attr, xhtml.Attribute{Key: k, Val: v})
}

func find(n *xhtml.Node, f func(*xhtml.Node) bool) *xhtml.Node {
	if f(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := find(c, f); r != nil {
			return r
		}
	}
	return nil
}

func byClass(n *xhtml.Node, c string) *xhtml.Node {
	return find(n, func(x *xhtml.Node) bool { return x.Type == xhtml.ElementNode && hasClass(x, c) })
}

func text(n *xhtml.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		if x.Type == xhtml.TextNode {
			b.WriteString(x.Data)
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}

func elem(tag string, class string) *xhtml.Node {
	n := &xhtml.Node{Type: xhtml.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag))}
	if class != "" {
		n.Attr = []xhtml.Attribute{{Key: "class", Val: class}}
	}
	return n
}

func moveChildren(dst, src *xhtml.Node) {
	for c := src.FirstChild; c != nil; {
		next := c.NextSibling
		src.RemoveChild(c)
		dst.AppendChild(c)
		c = next
	}
}

func titleCase(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || strings.ContainsAny(s, "{$}") || s == "none" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// convertWikidot cleans an imported wikidot page body.
func convertWikidot(src string) (string, Meta) {
	var meta Meta
	doc, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return src, meta
	}
	root := find(doc, func(n *xhtml.Node) bool { return n.Type == xhtml.ElementNode && attr(n, "id") == "page-content" })
	if root == nil {
		root = find(doc, func(n *xhtml.Node) bool { return n.DataAtom == atom.Body })
		if root == nil {
			return src, meta
		}
	}

	var walk func(n *xhtml.Node)
	walk = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == xhtml.CommentNode {
				n.RemoveChild(c)
				c = next
				continue
			}
			if c.Type != xhtml.ElementNode {
				c = next
				continue
			}
			switch {
			case c.DataAtom == atom.Script || c.DataAtom == atom.Style || c.DataAtom == atom.Noscript:
				n.RemoveChild(c)
			case c.DataAtom == atom.Iframe:
				p := elem("p", "embed-note")
				p.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: "An embedded component of the original page is not shown here."})
				n.InsertBefore(p, c)
				n.RemoveChild(c)
			case attr(c, "id") == "toc-action-bar" ||
				hasClass(c, "page-rate-widget-box") || hasClass(c, "rate-box-with-credit-button") ||
				hasClass(c, "creditRate") || hasClass(c, "licensebox") || hasClass(c, "modalcontainer") ||
				hasClass(c, "heritage-rating-module") || hasClass(c, "rateBox"):
				n.RemoveChild(c)
			case hasClass(c, "anom-bar-container") || hasClass(c, "anom-bar-esoteric") || hasClass(c, "anom-bar"):
				bar := c
				if !hasClass(bar, "anom-bar-container") {
					if x := byClass(c, "anom-bar-container"); x != nil {
						bar = x
					}
				}
				if m := clearRe.FindStringSubmatch(attr(bar, "class")); m != nil {
					n, _ := strconv.Atoi(m[1])
					meta.Clearance = clamp(n, 0, 5)
				}
				meta.Item = text(byClass(c, "number"))
				if x := byClass(c, "contain-class"); x != nil {
					meta.Class = titleCase(text(byClass(x, "class-text")))
				}
				if x := byClass(c, "second-class"); x != nil {
					meta.Secondary = titleCase(text(byClass(x, "class-text")))
				}
				if x := byClass(c, "disrupt-class"); x != nil {
					meta.Disruption = titleCase(text(byClass(x, "class-text")))
				}
				if x := byClass(c, "risk-class"); x != nil {
					meta.Risk = titleCase(text(byClass(x, "class-text")))
				}
				n.RemoveChild(c)
			case hasClass(c, "collapsible-block"):
				d := elem("details", "fold")
				s := elem("summary", "")
				label := strings.TrimLeft(text(byClass(c, "collapsible-block-folded")), "+-−▸▶►⊞ \u00a0")
				if label == "" {
					label = "Show more"
				}
				s.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: label})
				d.AppendChild(s)
				body := elem("div", "fold-body")
				if content := byClass(c, "collapsible-block-content"); content != nil {
					walk(content)
					moveChildren(body, content)
				}
				d.AppendChild(body)
				n.InsertBefore(d, c)
				n.RemoveChild(c)
			case hasClass(c, "yui-navset"):
				tabs := elem("div", "tabs")
				setAttr(tabs, "data-tabs", "")
				var labels []string
				if nav := byClass(c, "yui-nav"); nav != nil {
					for li := nav.FirstChild; li != nil; li = li.NextSibling {
						if li.DataAtom == atom.Li {
							labels = append(labels, text(li))
						}
					}
				}
				if content := byClass(c, "yui-content"); content != nil {
					i := 0
					for p := content.FirstChild; p != nil; {
						pn := p.NextSibling
						if p.Type == xhtml.ElementNode {
							sec := elem("section", "tab-panel")
							h := elem("h4", "tab-label")
							l := "Tab " + strconv.Itoa(i+1)
							if i < len(labels) && labels[i] != "" {
								l = labels[i]
							}
							h.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: l})
							sec.AppendChild(h)
							walk(p)
							moveChildren(sec, p)
							tabs.AppendChild(sec)
							i++
						}
						p = pn
					}
				}
				n.InsertBefore(tabs, c)
				n.RemoveChild(c)
			case hasClass(c, "printuser"):
				s := elem("span", "user")
				s.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: text(c)})
				n.InsertBefore(s, c)
				n.RemoveChild(c)
			default:
				fixElement(c)
				walk(c)
			}
			c = next
		}
	}
	walk(root)
	stripLeadInfo(root, &meta)

	var b strings.Builder
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		_ = xhtml.Render(&b, c)
	}
	return b.String(), meta
}

func fixElement(c *xhtml.Node) {
	switch c.DataAtom {
	case atom.A:
		href := attr(c, "href")
		if m := scrollRe.FindStringSubmatch(attr(c, "onclick")); m != nil {
			setAttr(c, "href", "#"+m[1])
		} else if strings.HasPrefix(href, "javascript:") {
			setAttr(c, "href", "#")
		} else if m := wikiHostRe.FindStringSubmatch(href); m != nil {
			setAttr(c, "href", m[1]+m[2])
			if m[1] == "" {
				setAttr(c, "href", "/")
			}
		}
	case atom.Img:
		src := attr(c, "src")
		if strings.HasPrefix(src, "/local--files/") {
			setAttr(c, "src", "https://scp-wiki.wdfiles.com"+src)
		} else if strings.HasPrefix(src, "http://scp-wiki.wdfiles.com") {
			setAttr(c, "src", "https"+src[4:])
		}
		setAttr(c, "loading", "lazy")
		setAttr(c, "decoding", "async")
	}
}

// stripLeadInfo removes the leading "Item #:" / "Object Class:" paragraphs of
// classic articles, since the page header shows them, and records the values.
func stripLeadInfo(root *xhtml.Node, meta *Meta) {
	seen := 0
	for c := root.FirstChild; c != nil && seen < 8; {
		next := c.NextSibling
		if c.Type == xhtml.ElementNode {
			seen++
			if c.DataAtom == atom.P {
				t := text(c)
				if strings.Contains(t, "Special Containment Procedures") || strings.HasPrefix(t, "Description") {
					return
				}
				if m := itemLineRe.FindStringSubmatch(t); m != nil && len(t) < 60 {
					if meta.Item == "" {
						meta.Item = m[1]
					}
					root.RemoveChild(c)
				} else if m := classRe2.FindStringSubmatch(t); m != nil && len(t) < 60 {
					if meta.Class == "" {
						meta.Class = titleCase(strings.Fields(m[1])[0])
					}
					root.RemoveChild(c)
				}
			}
		}
		c = next
	}
}
