package shared

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// TestStaticChecksCatchViolations feeds crafted documents and asserts the
// returned slice contains a substring naming the rule.
func TestStaticChecksCatchViolations(t *testing.T) {
	tests := []struct {
		name     string
		doc      string
		contains string
	}{
		{
			name:     "no charset in first 1KB",
			doc:      strings.Repeat("x", 1024) + `<meta charset="utf-8">`,
			contains: "charset",
		},
		{
			name:     "remote reference",
			doc:      `<link href="https://fonts.googleapis.com/css?family=Open+Sans">`,
			contains: "remote reference",
		},
		{
			name:     "title attribute on .why button",
			doc:      `<button class="why" title="Click for details">?</button>`,
			contains: "title attribute",
		},
		{
			name:     "SQL in pre",
			doc:      `<pre>SELECT 1</pre>`,
			contains: "SQL",
		},
		{
			name:     "SQL in code",
			doc:      `<code>SELECT * FROM accounts</code>`,
			contains: "SQL",
		},
		{
			name:     "raw hex colour",
			doc:      `<td style="color: #ff0000">Red text</td>`,
			contains: "raw colour",
		},
		{
			name:     "raw rgba colour",
			doc:      `<div style="background: rgba(1,2,3,.4)">Box</div>`,
			contains: "raw colour",
		},
		{
			name:     "second y-axis",
			doc:      `<div class="chart" data-axis-right="true">`,
			contains: "second y-axis",
		},
		{
			name:     "amber outside allowed classes",
			doc:      `<span class="metric" style="color: amber">Warning</span>`,
			contains: "amber",
		},
		{
			name:     "second style element",
			doc:      `<style>body{}</style><style>.x{}</style>`,
			contains: "one <style>",
		},
		{
			name:     "second script element",
			doc:      `<script>console.log(1)</script><script>console.log(2)</script>`,
			contains: "executable <script>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violations := StaticChecks([]byte(tt.doc))
			if len(violations) == 0 {
				t.Fatalf("expected violation mentioning %q, got none", tt.contains)
			}
			found := false
			for _, v := range violations {
				if strings.Contains(v, tt.contains) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected a violation mentioning %q, got: %v", tt.contains, violations)
			}
		})
	}
}

// TestStaticChecksPassCleanReport renders a representative report through
// Render and asserts StaticChecks returns an empty slice. This is the case
// that fails if the strip is implemented wrong, because the vendored
// stylesheet contains both a raw rgba() and two amber references.
func TestStaticChecksPassCleanReport(t *testing.T) {
	// Build a minimal valid report
	r := Report{
		Org:         "Cloud Financial Operations",
		Title:       "Test Report",
		Slug:        "test",
		Month:       time.Now().Format("2006-01"),
		Metric:      "Net amortized cost",
		GeneratedAt: "2026-11-25 09:00:00 UTC",
		Meta: []MetaPair{
			{Term: "Report window", Value: "2026-10"},
		},
		Panels: []Panel{
			{
				Scope: Scope{ID: "all", Label: "All payers"},
				Sections: []Section{
					{
						ID:      "s-test",
						Title:   "Test Section",
						Lede:    "This is a test section.",
						Partial: "", // empty partial is valid
					},
				},
			},
		},
		Footnotes: []string{"Test footnote."},
	}

	var buf bytes.Buffer
	if err := Render(&buf, r); err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	violations := StaticChecks(buf.Bytes())
	if len(violations) > 0 {
		t.Errorf("expected no violations on clean report, got: %v", violations)
	}
}

// TestStaticChecksSeeThroughToMarkup verifies that a document carrying the
// real vendored stylesheet plus a raw colour in markup yields exactly one
// violation. A strip that silently swallowed the markup too would pass
// TestStaticChecksPassCleanReport while checking nothing at all.
func TestStaticChecksSeeThroughToMarkup(t *testing.T) {
	// Build a minimal valid report to get the stylesheet
	r := Report{
		Org:         "Cloud Financial Operations",
		Title:       "Test Report",
		Slug:        "test",
		Month:       time.Now().Format("2006-01"),
		Metric:      "Net amortized cost",
		GeneratedAt: "2026-11-25 09:00:00 UTC",
		Meta: []MetaPair{
			{Term: "Report window", Value: "2026-10"},
		},
		Panels: []Panel{
			{
				Scope: Scope{ID: "all", Label: "All payers"},
				Sections: []Section{
					{
						ID:      "s-test",
						Title:   "Test Section",
						Lede:    "Clean section.",
						Partial: "",
					},
				},
			},
		},
		Footnotes: []string{"Test footnote."},
	}

	var buf bytes.Buffer
	if err := Render(&buf, r); err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	// Now inject a colour violation into the rendered HTML
	html := buf.String()
	html = strings.Replace(html, "Clean section.", `Clean section. <td style="color:#ff0000">Red</td>`, 1)

	violations := StaticChecks([]byte(html))
	if len(violations) != 1 {
		t.Fatalf("expected exactly one violation, got %d: %v", len(violations), violations)
	}
	if !strings.Contains(violations[0], "#ff0000") {
		t.Errorf("expected violation to mention #ff0000, got: %q", violations[0])
	}
	if !strings.Contains(violations[0], "raw colour") {
		t.Errorf("expected violation to mention 'raw colour', got: %q", violations[0])
	}
}

// TestStaticChecksAllowsAmberInProvenanceAndChips verifies that amber is
// allowed in class="provenance" and class="chip..." contexts.
func TestStaticChecksAllowsAmberInProvenanceAndChips(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{
			name: "amber in provenance",
			doc:  `<div class="provenance"><style>:root{--amber:#f90} .provenance{color:var(--amber)}</style></div>`,
		},
		{
			name: "amber in chip-open",
			doc:  `<div class="chip-open"><style>:root{--amber:#f90} .chip-open{border:1px solid var(--amber)}</style></div>`,
		},
		{
			name: "amber in chip-closed",
			doc:  `<div class="chip-closed"><style>:root{--amber:#f90} .chip-closed{background:var(--amber)}</style></div>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violations := StaticChecks([]byte(tt.doc))
			for _, v := range violations {
				if strings.Contains(v, "amber") {
					t.Errorf("expected no amber violation in %s, got: %q", tt.name, v)
				}
			}
		})
	}
}

// TestStaticChecksAllowsJSONDataIsland verifies that a JSON data island
// (non-executable script) is exempt from the script count.
func TestStaticChecksAllowsJSONDataIsland(t *testing.T) {
	doc := `<script>console.log('behavior')</script><script type="application/json" id="source-data">{"x":1}</script>`
	violations := StaticChecks([]byte(doc))
	for _, v := range violations {
		if strings.Contains(v, "one <script>") {
			t.Errorf("expected no violation for JSON data island, got: %q", v)
		}
	}
}

// TestRawColourDoesNotFireOnOrdinaryText verifies that the colour check does
// not fire on hex-shaped strings in text content, hrefs, or other non-CSS
// contexts. These are legitimate data values, not colour literals.
func TestRawColourDoesNotFireOnOrdinaryText(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{
			name: "account alias with hex pattern",
			doc:  `<td class="k">team#1234ab</td>`,
		},
		{
			name: "service name with hex pattern",
			doc:  `<td class="k">Amazon EC2 #abc</td>`,
		},
		{
			name: "ticket number in footnote",
			doc:  `<p>see ticket #4521 for detail</p>`,
		},
		{
			name: "anchor href",
			doc:  `<a href="#abcdef">jump</a>`,
		},
		{
			name: "hex in class name",
			doc:  `<div class="item-#ff00aa">content</div>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violations := StaticChecks([]byte(tt.doc))
			for _, v := range violations {
				if strings.Contains(v, "raw colour") {
					t.Errorf("expected no colour violation for %s, got: %q", tt.name, v)
				}
			}
		})
	}
}

// TestRawColourFiresOnCSSContexts verifies that the colour check fires on
// raw colour literals in CSS contexts: style attributes and SVG presentation
// attributes.
func TestRawColourFiresOnCSSContexts(t *testing.T) {
	tests := []struct {
		name     string
		doc      string
		contains string
	}{
		{
			name:     "hex in style attribute",
			doc:      `<td style="color:#ff0000">Red</td>`,
			contains: "#ff0000",
		},
		{
			name:     "rgba in style attribute",
			doc:      `<td style="background:rgba(1,2,3,.4)">Box</td>`,
			contains: "rgba(1,2,3,.4)",
		},
		{
			name:     "hex in SVG fill",
			doc:      `<rect fill="#112233" width="10"/>`,
			contains: "#112233",
		},
		{
			name:     "hex in SVG stroke",
			doc:      `<line stroke="#aabbcc" x1="0"/>`,
			contains: "#aabbcc",
		},
		{
			name:     "rgb in color attribute",
			doc:      `<text color="rgb(100,200,50)">Label</text>`,
			contains: "rgb(100,200,50)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violations := StaticChecks([]byte(tt.doc))
			found := false
			for _, v := range violations {
				if strings.Contains(v, "raw colour") && strings.Contains(v, tt.contains) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected violation mentioning %q for %s, got: %v", tt.contains, tt.name, violations)
			}
		})
	}
}

// TestDuplicateIDsAreReported covers the duplicate-id check directly.
//
// Every scope panel is in the document at once (R-2.13), so the same section
// repeated under each scope would collide on ids were they not namespaced.
// sectionAnchorID namespaces section anchors; table ids and the caption ids
// derived from them are not namespaced yet, and this check is what will fail
// when a report first renders one table under two scopes.
func TestDuplicateIDsAreReported(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want bool // want a violation
	}{
		{
			name: "every id unique",
			doc:  `<div id="a"></div><div id="b"></div><p id="c"></p>`,
			want: false,
		},
		{
			name: "one id used twice",
			doc:  `<div id="t-account"></div><div id="t-account"></div>`,
			want: true,
		},
		{
			name: "the caption collision a shared table produces",
			doc: `<div class="tw" id="t-account"><table aria-describedby="t-account-cap"></table></div>` +
				`<p class="tcap" id="t-account-cap">Share is of total.</p>` +
				`<div class="tw" id="t-account"><table aria-describedby="t-account-cap"></table></div>` +
				`<p class="tcap" id="t-account-cap">Share is of total.</p>`,
			want: true,
		},
		{
			name: "an empty id is not a duplicate of another empty id",
			doc:  `<div id=""></div><div id=""></div>`,
			want: false,
		},
		{
			name: "a class that repeats is not an id",
			doc:  `<div class="tw" id="a"></div><div class="tw" id="b"></div>`,
			want: false,
		},
		{
			name: "aria-describedby repeating a live id is not a second id",
			doc:  `<table aria-describedby="cap1"></table><p id="cap1"></p>`,
			want: false,
		},
		{
			// The regexp requires whitespace before id=, so an attribute whose
			// name merely ends in "id" is not read as one. Without that guard
			// the repeated data-scope-id below is a phantom duplicate and the
			// check cries wolf on a perfectly good document.
			name: "an attribute name ending in id is not an id attribute",
			doc:  `<div data-scope-id="prod" id="a"></div><div data-scope-id="prod" id="b"></div>`,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := checkDuplicateIDs([]byte(tc.doc))
			if tc.want && len(got) == 0 {
				t.Errorf("no violation reported for:\n%s", tc.doc)
			}
			if !tc.want && len(got) != 0 {
				t.Errorf("violation %v reported for a clean document:\n%s", got, tc.doc)
			}
		})
	}
}

// TestStaticChecksRunsTheDuplicateIDCheck: the check only does its job if
// StaticChecks calls it. Every later task's render tests go through
// StaticChecks and nothing else, so an unwired check is an absent one.
func TestStaticChecksRunsTheDuplicateIDCheck(t *testing.T) {
	doc := `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>T</title>` +
		`<style></style></head><body>` +
		`<div id="t-account"></div><div id="t-account"></div>` +
		`<script></script></body></html>`

	var found bool
	for _, v := range StaticChecks([]byte(doc)) {
		if strings.Contains(v, "duplicate element id") {
			found = true
		}
	}
	if !found {
		t.Error("StaticChecks does not report duplicate ids; the check is not wired in")
	}
}

// TestDuplicateIDCheckNamesTheOffender: a check that fires without saying
// which id collided sends the reader looking through the whole document.
func TestDuplicateIDCheckNamesTheOffender(t *testing.T) {
	got := checkDuplicateIDs([]byte(`<div id="t-account"></div><div id="t-account"></div>`))
	if len(got) != 1 {
		t.Fatalf("got %d violations, want 1: %v", len(got), got)
	}
	if !strings.Contains(got[0], "t-account") {
		t.Errorf("violation %q does not name the duplicated id", got[0])
	}
	if !strings.Contains(got[0], "2") {
		t.Errorf("violation %q does not say how many times it appeared", got[0])
	}
}

// TestMultiScopeReportWithDistinctIDsIsClean is the no-false-positive guard:
// a real two-scope render, with the tables given the distinct ids a report is
// expected to give them, must pass.
func TestMultiScopeReportWithDistinctIDsIsClean(t *testing.T) {
	r := twoPanelReport()
	for i := range r.Panels {
		scope := r.Panels[i].Scope.ID
		r.Panels[i].Sections = []Section{{
			ID:      "s-account",
			Title:   "Cost by account",
			Partial: "section_table",
			VM: Table{
				ID:      "t-account-" + scope,
				Name:    "cost-by-account",
				Caption: "Share is of total net amortized cost.",
				Filter:  &Filter{Placeholder: "Filter account…", Noun: "accounts"},
				Cols:    []Col{{Head: "Account"}, {Head: "Jul", Numeric: true}},
				Rows:    []Row{{Cells: []Cell{Key("Production"), Num("$4.90M")}}},
			},
		}}
	}
	r.SourceJSON = `{"meta":{"report":"exec-summary"}}`

	doc := renderString(t, r)
	if v := StaticChecks([]byte(doc)); len(v) != 0 {
		t.Errorf("a two-scope report with distinct table ids reported %d violations: %v", len(v), v)
	}
}

// TestStaticChecksDoesNotModifyItsInput covers a defect found while rendering
// a report twice: the strip used to append into a sub-slice of the caller's
// document, writing "</style>" over the bytes that followed the element. A
// caller that verified a document and then wrote it out shipped a corrupted
// one, and the corruption was invisible to the checks themselves.
func TestStaticChecksDoesNotModifyItsInput(t *testing.T) {
	doc := []byte(`<!doctype html><html><head><meta charset="utf-8">` +
		`<style>.t{color:var(--ink)}</style></head><body>` +
		`<div class="shell" data-report="costs"><p>after the style</p></div>` +
		`<script>var a = 1;</script></body></html>`)

	before := string(doc)
	StaticChecks(doc)
	if string(doc) != before {
		t.Errorf("StaticChecks modified the document it was given:\n got %q\nwant %q", doc, before)
	}
}
