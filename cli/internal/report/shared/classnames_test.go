package shared

import (
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestEveryClassNameIsStyled is the check that would have caught both of the
// defects the whole-branch review found, and it is the cheapest one in the
// wave: markup written without reading the stylesheet it ships with.
//
// The figure partial invented .figure, .fig-title, .fig-cap, .leg-item and
// .swatch, five names report.css does not define. The visible half was a chart
// title rendering as body text; the invisible half was a legend swatch
// matching `.legend span` instead of `.legend i`, taking display:flex with no
// dimensions — a zero-size box with a background, on every multi-series chart
// and therefore on no chart this branch renders.
//
// Both sources are walked, because neither alone is enough:
//
//   - the template files, which carry the literal class attributes, including
//     ones no fixture here happens to render;
//   - a rendered document, which is where the names Go computes end up —
//     tableClass, cellClass, rowClass, CSSClasses and the Chip helper never
//     write the string class="…" anywhere a scan could find it.
//
// Anything genuinely unstyled goes in unstyledClasses with its reason. The
// list is meant to stay short: a name that is not in the stylesheet and not in
// the list is a defect, not a style.
func TestEveryClassNameIsStyled(t *testing.T) {
	css := string(InlineCSS())

	for _, name := range collectClassNames(t) {
		if unstyledClasses[name] != "" {
			continue
		}
		if !definesClass(css, name) {
			t.Errorf("the markup emits class %q and the stylesheet defines no rule for it; "+
				"write the markup report.css already styles, or add the rule as a local addition in assets.go "+
				"and record it in doc.go's deviation list", name)
		}
	}
}

// unstyledClasses are the names that carry no rule of their own on purpose.
// Each needs a reason, and "nothing broke" is not one.
var unstyledClasses = map[string]string{
	"rank": "modules.md § Cell kinds specifies <span class=\"rank num\">: .num gives it the typography " +
		"and upstream has no .rank rule. The hook exists for the exporter, which strips it (R-7.8).",
	"scopehead": "the shell's per-scope heading, which is an h2 and wants the h2 rules. The class is a " +
		"handle for the print PDF assertions and for a future upstream rule.",
}

// classAttrRE finds a literal class attribute. A value containing a template
// action is skipped by the walk: that name is computed in Go and is caught
// through the rendered document instead.
var classAttrRE = regexp.MustCompile(`class="([^"]*)"`)

// templateCommentRE matches a {{/* … */}} comment. Every partial opens with
// one explaining itself, and they quote markup — including the wrong markup
// they exist to warn about — so they are removed before the scan rather than
// read as emitted classes.
var templateCommentRE = regexp.MustCompile(`(?s)\{\{-? */\*.*?\*/ *-?\}\}`)

// definesClass reports whether the stylesheet carries a selector for name. The
// boundary matters: .k must not be satisfied by .k-label.
func definesClass(css, name string) bool {
	re := regexp.MustCompile(`\.` + regexp.QuoteMeta(name) + `([^0-9A-Za-z_-]|$)`)
	return re.MatchString(css)
}

// collectClassNames returns every class name the layer emits, from the
// template sources and from a rendered document, sorted and deduplicated so a
// failure prints the same list every time.
func collectClassNames(t *testing.T) []string {
	t.Helper()

	seen := map[string]bool{}
	add := func(attr string) {
		// A class attribute that is entirely a template action is computed in
		// Go; the rendered document below covers it.
		if strings.Contains(attr, "{{") {
			return
		}
		for _, name := range strings.Fields(attr) {
			seen[name] = true
		}
	}

	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(names) == 0 {
		t.Fatalf("glob templates: %v (%d matched)", err, len(names))
	}
	for _, name := range names {
		body, err := fs.ReadFile(templateFS, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		markup := templateCommentRE.ReplaceAllString(string(body), "")
		for _, m := range classAttrRE.FindAllStringSubmatch(markup, -1) {
			add(m[1])
		}
	}

	// The rendered half. browserReport is the widest fixture in the package —
	// two scopes, four tables, a figure, KPIs with provenance, a spanned body,
	// a pinned total, disclosure rows and a filter — and classCoverageReport
	// adds the kinds it does not reach.
	for _, doc := range []string{renderString(t, browserReport()), renderString(t, classCoverageReport())} {
		for _, m := range classAttrRE.FindAllStringSubmatch(doc, -1) {
			add(m[1])
		}
	}

	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// classCoverageReport renders the cell kinds, tones and table variants
// browserReport does not: a chip, an editorial gloss, a quiet cell, a
// sparkline, a two-series legend, a KPI with no value and a KPI with a tone.
func classCoverageReport() Report {
	table := Table{
		ID:      "kinds",
		Name:    "kinds",
		Cols:    []Col{{Head: "Key"}, {Head: "State"}, {Head: "Trend"}, {Head: "Amount", Numeric: true}},
		Caption: "Every cell kind the module draws.",
		Zebra:   true,
		Compact: true,
		Rows: []Row{
			{Cells: []Cell{
				KeyGloss("acct-01", "platform"),
				Chip("Critical", "crit"),
				SparklineCell([]float64{1, 2, 3}, HigherIsWorse),
				{Text: "$1,000", Class: "n", Tone: "bad"},
			}},
			{Cells: []Cell{
				Key("acct-02"), Chip("Open", "open"), SparklineCell([]float64{3, 2, 1}, HigherIsWorse),
				{Text: "$900", Class: "n", Tone: "good"},
			}},
			{Kind: RowSub, Cells: []Cell{Quiet("detail"), Quiet(""), Quiet(""), Quiet("")}},
			{Kind: RowTotal, Cells: []Cell{Key("Total"), {}, {}, Num("$1,900")}},
		},
	}

	chart := LineChart{
		Title:   "Two series",
		XLabels: []string{"Jan", "Feb"},
		Series: []Series{
			{Label: "A", Values: []float64{10, 20}, EndRaw: "20"},
			{Label: "B", Values: []float64{15, 25}, EndRaw: "25"},
		},
		YTicks: []Tick{{Value: 0, Label: "0"}, {Value: 30, Label: "30"}},
		Zero:   true,
	}
	figTable := Table{ID: "two-series", Name: "two-series", Cols: []Col{{Head: "Month"}}, Rows: []Row{}}

	delta := NewComparison(-120, func(f float64) string { return "−$120" })
	return Report{
		Org:         "Cloud Financial Operations",
		Title:       "Class coverage",
		Slug:        "coverage",
		Month:       "2026-07",
		Metric:      "Net amortized cost",
		GeneratedAt: "2026-07-02 00:00:00 UTC",
		Provenance:  &Banner{Label: "Sample data", Text: "Sanitized run."},
		Panels: []Panel{{
			Scope: Scope{ID: "all", Label: "All accounts"},
			Sections: []Section{
				{
					ID: "s-kpis", Title: "Summary", Lede: "Every KPI state.",
					Partial: "section_kpis",
					VM: KPIRow{KPIs: []KPI{
						{Label: "Spend", Value: "$1,900", Comparison: &delta, Polarity: HigherIsWorse, Why: "Total for the window."},
						{Label: "Unavailable", Polarity: Neutral},
					}},
				},
				{ID: "s-kinds", Title: "Cell kinds", Partial: "section_table", VM: table},
				{
					ID: "s-two", Title: "Two series", Partial: "section_figure",
					VM: Figure{Title: "Two series", Cap: "Both series.", Chart: &chart, Table: &figTable},
				},
			},
		}},
		Footnotes: []string{"A fixture."},
	}
}
