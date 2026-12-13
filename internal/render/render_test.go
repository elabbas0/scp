package render

import (
	"strings"
	"testing"
)

func TestClearHidesRestrictedText(t *testing.T) {
	src := "Public.\n\n:::clearance 4\nThe secret custodian.\n:::\n\nInline {{L3:hidden name}} here.\n\n:::o5\nCouncil only.\n:::\n"
	res := Markdown(src, nil)
	if res.Meta.MaxLevel != 5 {
		t.Fatalf("MaxLevel = %d, want 5", res.Meta.MaxLevel)
	}
	for lv, want := range map[int][]string{
		0: {"Public."},
		3: {"Public.", "hidden name"},
		4: {"secret custodian", "hidden name"},
		5: {"secret custodian", "hidden name", "Council only."},
	} {
		out := Clear(res.HTML, lv)
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("level %d: missing %q", lv, w)
			}
		}
	}
	low := Clear(res.HTML, 2)
	for _, leak := range []string{"secret custodian", "hidden name", "Council only"} {
		if strings.Contains(low, leak) {
			t.Errorf("level 2 output leaks %q", leak)
		}
	}
	if strings.Contains(res.Text, "custodian") || strings.Contains(res.Text, "hidden") || strings.Contains(res.Text, "Council only") {
		t.Errorf("search text leaks restricted content: %q", res.Text)
	}
}

func TestNestedClearance(t *testing.T) {
	res := Markdown(":::clearance 2\nouter\n:::clearance 4\ninner\n:::\nafter\n:::\n", nil)
	out := Clear(res.HTML, 3)
	if !strings.Contains(out, "outer") || !strings.Contains(out, "after") || strings.Contains(out, "inner") {
		t.Fatalf("nested clearance wrong at level 3: %s", out)
	}
}

func TestFootnotesAcrossContainers(t *testing.T) {
	res := Markdown("Claim.[^1]\n\n:::collapsible More\nText\n:::\n\n[^1]: Source.\n", nil)
	if !strings.Contains(res.HTML, `class="footnotes"`) || !strings.Contains(res.HTML, "<details") {
		t.Fatalf("footnotes or container missing: %s", res.HTML)
	}
}

func TestFrontMatterAndSanitize(t *testing.T) {
	res := Markdown("---\nitem: SCP-1\nclass: Keter\nclearance: 3\n---\n<script>alert(1)</script><img src=x onerror=alert(1)><a href=\"javascript:alert(1)\">x</a>\n", nil)
	if res.Meta.Item != "SCP-1" || res.Meta.Class != "Keter" || res.Meta.Clearance != 3 {
		t.Fatalf("meta = %+v", res.Meta)
	}
	for _, bad := range []string{"<script", "onerror", "javascript:"} {
		if strings.Contains(res.HTML, bad) {
			t.Errorf("sanitizer let through %q: %s", bad, res.HTML)
		}
	}
}

func TestSentinelsCannotBeForged(t *testing.T) {
	res := Markdown("<!--clr:0:b-->x<!--/clr-->", nil)
	if strings.Contains(res.HTML, "<!--clr") {
		t.Fatalf("author comment survived: %s", res.HTML)
	}
}

func TestRedactionMarks(t *testing.T) {
	res := Markdown("Found in ████ at [DATA EXPUNGED]. `[REDACTED]`", nil)
	if !strings.Contains(res.HTML, `<span class="blk">████</span>`) || !strings.Contains(res.HTML, `<span class="xp">[DATA EXPUNGED]</span>`) {
		t.Fatalf("marks not styled: %s", res.HTML)
	}
	if strings.Contains(res.HTML, `<code><span`) {
		t.Fatalf("code was transformed: %s", res.HTML)
	}
}

func TestWikiLinks(t *testing.T) {
	res := Markdown("See [[SCP 173]] and [[nope|missing]].", func(s string) bool { return s == "scp-173" })
	if !strings.Contains(res.HTML, `<a class="wl" href="/scp-173">SCP 173</a>`) || !strings.Contains(res.HTML, `class="wl new" href="/nope"`) {
		t.Fatalf("links: %s", res.HTML)
	}
}

func TestScopeCSS(t *testing.T) {
	cases := map[string]string{
		"p{color:red}":                           ".page p{color:red}",
		"body{background:#000}":                  ".page{background:#000}",
		"#page-content .x, h1{margin:0}":         ".page .x,.page h1{margin:0}",
		"#page-title{font-size:3em}":             ".page .page-title{font-size:3em}",
		":root{--a:1}":                           ".page{--a:1}",
		"body.dark p{x:y}":                       ".page.dark p{x:y}",
		"@import url(x.css); a{b:c}":             ".page a{b:c}",
		"@media (max-width:600px){p{a:b}}":       "@media (max-width:600px){.page p{a:b}",
		"@keyframes k{from{a:b}to{a:c}}":         "@keyframes k{from{a:b}to{a:c}}",
		"p::after{content:'</style><script>'}":   `\3c /style>`,
		"html body #page-content div{color:red}": ".page div{color:red}",
	}
	for in, want := range cases {
		got := ScopeCSS(in)
		if !strings.Contains(got, want) {
			t.Errorf("ScopeCSS(%q) = %q, want it to contain %q", in, got, want)
		}
		if strings.Contains(strings.ToLower(got), "</style") {
			t.Errorf("ScopeCSS(%q) can close the style element: %q", in, got)
		}
	}
}

func TestLegacyConversion(t *testing.T) {
	src := `<html><body><div id="page-content">
<div class="anom-bar-container item-SCP-7000 clear-3 keter"><div class="anom-bar"><div class="top-left-box"><span class="number">SCP-7000</span></div>
<div class="contain-class"><div class="class-text">keter</div></div><div class="second-class"><div class="class-text">inimical</div></div>
<div class="disrupt-class"><div class="class-text">amida</div></div><div class="risk-class"><div class="class-text">critical</div></div></div></div>
<div class="collapsible-block"><div class="collapsible-block-folded"><a class="collapsible-block-link" href="javascript:;">+ Show log</a></div>
<div class="collapsible-block-unfolded" style="display:none"><div class="collapsible-block-content"><p>Log text</p></div></div></div>
<p>See <a href="https://scp-wiki.wikidot.com/scp-173">173</a><sup class="footnoteref"><a id="footnoteref-1" href="javascript:;" onclick="WIKIDOT.page.utils.scrollToReference('footnote-1')">1</a></sup></p>
<div class="page-rate-widget-box">rate</div><script>evil()</script>
</div></body></html>`
	res := Legacy(src, Meta{}, nil)
	m := res.Meta
	if m.Item != "SCP-7000" || m.Class != "Keter" || m.Secondary != "Inimical" || m.Disruption != "Amida" || m.Risk != "Critical" || m.Clearance != 3 {
		t.Errorf("ACS meta = %+v", m)
	}
	h := res.HTML
	for _, want := range []string{`<details class="fold"><summary>Show log</summary>`, `href="/scp-173"`, `href="#footnote-1"`, "Log text"} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q in %s", want, h)
		}
	}
	for _, bad := range []string{"anom-bar", "rate", "evil", "onclick", "javascript"} {
		if strings.Contains(h, bad) {
			t.Errorf("left %q in %s", bad, h)
		}
	}
}

func TestClassicLeadStripped(t *testing.T) {
	res := Legacy(`<div id="page-content"><p><strong>Item #:</strong> SCP-173</p><p><strong>Object Class:</strong> Euclid</p><p><strong>Special Containment Procedures:</strong> Keep watching.</p></div>`, Meta{}, nil)
	if res.Meta.Item != "SCP-173" || res.Meta.Class != "Euclid" {
		t.Fatalf("meta = %+v", res.Meta)
	}
	if strings.Contains(res.HTML, "Item #") || !strings.Contains(res.HTML, "Keep watching") {
		t.Fatalf("html = %s", res.HTML)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"SCP 173": "scp-173", "Sandbox:My Draft!": "sandbox:my-draft", "--x--": "x"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkClear(b *testing.B) {
	res := Markdown(strings.Repeat("Paragraph text here.\n\n:::clearance 4\nSecret.\n:::\n\n", 200), nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Clear(res.HTML, 2)
	}
}
