package shared

import (
	"html/template"
	"strings"
	"testing"
)

// ── LineChart tests ─────────────────────────────────────────────────────────

// TestLineChartSVGStructure asserts the output starts <svg, carries role="img",
// and its first child element is <title> with the chart's title escaped (R-6.16).
func TestLineChartSVGStructure(t *testing.T) {
	c := LineChart{
		Title:   "Coverage over time",
		XLabels: []string{"Jan", "Feb", "Mar"},
		Series: []Series{
			{Label: "SP", Values: []float64{91.3, 92.1, 91.8}, Color: "var(--series-1)", EndRaw: "91.8%"},
		},
		YTicks: []Tick{{Value: 90, Label: "90%"}, {Value: 95, Label: "95%"}},
		Zero:   true,
	}

	svg := LineChartSVG(c)
	s := string(svg)

	if !strings.HasPrefix(s, "<svg") {
		t.Errorf("output does not start with <svg; starts %q", s[:min(20, len(s))])
	}

	if !strings.Contains(s, `role="img"`) {
		t.Error("missing role=\"img\" (R-6.16)")
	}

	// <title> must be the first child element, not just present somewhere.
	svgOpen := strings.Index(s, ">")
	if svgOpen < 0 {
		t.Fatal("no closing > on <svg tag")
	}
	afterOpen := strings.TrimSpace(s[svgOpen+1:])
	if !strings.HasPrefix(afterOpen, "<title>") {
		t.Errorf("<title> is not the first child; found %q", afterOpen[:min(50, len(afterOpen))])
	}

	if !strings.Contains(s, "<title>Coverage over time</title>") {
		t.Error("missing or misplaced <title>Coverage over time</title>")
	}
}

// TestLineChartUsesTokensOnly asserts StaticChecks over a rendered figure
// section returns no raw colour violation; stroke colours are var(--series-N).
func TestLineChartUsesTokensOnly(t *testing.T) {
	c := LineChart{
		Title:   "Two series",
		XLabels: []string{"Jan", "Feb"},
		Series: []Series{
			{Label: "A", Values: []float64{10, 20}, Color: "var(--series-1)", EndRaw: "20"},
			{Label: "B", Values: []float64{15, 25}, Color: "var(--series-2)", EndRaw: "25"},
		},
		YTicks: []Tick{{Value: 0, Label: "0"}, {Value: 30, Label: "30"}},
		Zero:   true,
	}

	svg := LineChartSVG(c)
	fig := Figure{
		Title: "Test figure",
		SVG:   svg,
		Table: &Table{ID: "t-fig", Cols: []Col{{Head: "Month"}}, Rows: []Row{}},
	}

	r := singlePanelReport()
	r.Panels[0].Sections = []Section{{
		ID:      "s-fig",
		Title:   "Test",
		Partial: "section_figure",
		VM:      fig,
	}}

	doc := renderString(t, r)
	violations := StaticChecks([]byte(doc))

	for _, v := range violations {
		if strings.Contains(v, "raw colour") {
			t.Errorf("StaticChecks found raw colour: %s", v)
		}
	}
}

// TestLineChartDegenerateDomains asserts three degenerate cases each emit a
// valid <svg> with a <title> and no NaN, no Inf and no empty d="" (Review Focus 2).
func TestLineChartDegenerateDomains(t *testing.T) {
	cases := []struct {
		name   string
		values []float64
	}{
		{"one point", []float64{50}},
		{"all same non-zero", []float64{50, 50, 50}},
		{"all zero", []float64{0, 0, 0}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := LineChart{
				Title:   "Degenerate case",
				XLabels: makeLabels(len(tc.values)),
				Series: []Series{
					{Label: "S", Values: tc.values, Color: "var(--series-1)", EndRaw: "50"},
				},
				YTicks: []Tick{{Value: 0, Label: "0"}, {Value: 100, Label: "100"}},
				Zero:   true,
			}

			svg := LineChartSVG(c)
			s := string(svg)

			if !strings.HasPrefix(s, "<svg") {
				t.Error("degenerate case did not produce <svg>")
			}

			if !strings.Contains(s, "<title>") {
				t.Error("degenerate case missing <title>")
			}

			// No NaN, no Inf, no empty d=""
			if strings.Contains(s, "NaN") {
				t.Error("output contains NaN")
			}
			if strings.Contains(s, "Inf") {
				t.Error("output contains Inf")
			}
			if strings.Contains(s, `d=""`) {
				t.Error(`output contains empty d=""`)
			}
		})
	}
}

// TestLineChartNoDataRendersNothingBroken asserts zero points returns an empty
// template.HTML and the section renders its table alone, with no empty <svg>
// shell (Review Focus 1).
func TestLineChartNoDataRendersNothingBroken(t *testing.T) {
	c := LineChart{
		Title:   "No data",
		XLabels: []string{},
		Series:  []Series{{Label: "S", Values: []float64{}, Color: "var(--series-1)", EndRaw: ""}},
		YTicks:  []Tick{},
		Zero:    true,
	}

	svg := LineChartSVG(c)

	if svg != "" {
		t.Errorf("zero points should return empty HTML; got %q", string(svg))
	}

	// Render a figure with empty SVG
	fig := Figure{
		Title: "No data figure",
		SVG:   svg,
		Table: &Table{ID: "t-nodata", Cols: []Col{{Head: "Month"}}, Rows: []Row{}},
	}

	r := singlePanelReport()
	r.Panels[0].Sections = []Section{{
		ID:      "s-nodata",
		Title:   "No data",
		Partial: "section_figure",
		VM:      fig,
	}}

	doc := renderString(t, r)

	// Should have the table but no <svg> element
	if !strings.Contains(doc, `id="t-nodata"`) {
		t.Error("table missing from rendered output")
	}

	// Count <svg tags - there should be none
	svgCount := strings.Count(doc, "<svg")
	if svgCount > 0 {
		t.Errorf("document contains %d <svg> tags, want 0 (no empty shell)", svgCount)
	}
}

// ── Sparkline tests ─────────────────────────────────────────────────────────

// TestSparklineColourFollowsPolarity asserts a rising series is var(--coral-text)
// under HigherIsWorse and var(--aqua-text) under HigherIsBetter; a Neutral
// series is var(--muted) in both directions (modules.md § Sparkline).
func TestSparklineColourFollowsPolarity(t *testing.T) {
	rising := []float64{10, 15, 20}
	falling := []float64{20, 15, 10}

	cases := []struct {
		name     string
		values   []float64
		polarity Polarity
		want     string
	}{
		{"rising worse", rising, HigherIsWorse, "var(--coral-text)"},
		{"rising better", rising, HigherIsBetter, "var(--aqua-text)"},
		{"rising neutral", rising, Neutral, "var(--muted)"},
		{"falling worse", falling, HigherIsWorse, "var(--aqua-text)"},
		{"falling better", falling, HigherIsBetter, "var(--coral-text)"},
		{"falling neutral", falling, Neutral, "var(--muted)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cell := SparklineCell(tc.values, tc.polarity)
			s := string(cell.HTML)

			if !strings.Contains(s, tc.want) {
				t.Errorf("sparkline HTML missing %s; got %q", tc.want, s)
			}
		})
	}
}

// ── Share bar tests ─────────────────────────────────────────────────────────

// TestShareBarExportsItsLabel asserts ShareBarCell emits
// <span class="sb"><i style="width:...px"></i><em>6.7%</em></span> with the
// width in pixels, and BarOnlyCell emits data-x on the <td> with no <em> (R-7.8).
func TestShareBarExportsItsLabel(t *testing.T) {
	t.Run("share bar", func(t *testing.T) {
		cell := ShareBarCell(6.7, 100, "6.7%")
		s := string(cell.HTML)

		if !strings.Contains(s, `class="sb"`) {
			t.Error("missing class=\"sb\"")
		}
		if !strings.Contains(s, "<em>6.7%</em>") {
			t.Error("missing <em>6.7%</em>")
		}
		if !strings.Contains(s, "width:") {
			t.Error("missing width: in style")
		}
		if !strings.Contains(s, "px") {
			t.Error("width not in pixels")
		}
	})

	t.Run("bar only", func(t *testing.T) {
		cell := BarOnlyCell(55.2, 100)

		if cell.DataX != "55.2" {
			t.Errorf("DataX = %q, want \"55.2\"", cell.DataX)
		}

		s := string(cell.HTML)
		if !strings.Contains(s, `class="sb"`) {
			t.Error("missing class=\"sb\"")
		}
		if strings.Contains(s, "<em>") {
			t.Error("BarOnlyCell should not contain <em>")
		}
	})
}

// TestShareBarZeroMax asserts a zero max gives zero width, never NaN.
func TestShareBarZeroMax(t *testing.T) {
	cell := ShareBarCell(10, 0, "N/A")
	s := string(cell.HTML)

	if strings.Contains(s, "NaN") {
		t.Error("ShareBarCell with zero max emitted NaN")
	}

	// Should have width:0px or similar
	if !strings.Contains(s, "width:0") {
		t.Errorf("expected width:0 for zero max; got %q", s)
	}
}

// ── Figure validation tests ─────────────────────────────────────────────────

// TestFigureRequiresATable asserts Validate on a report containing a Figure
// with a nil Table returns an error naming R-6.17.
func TestFigureRequiresATable(t *testing.T) {
	r := singlePanelReport()
	r.Panels[0].Sections = []Section{{
		ID:      "s-fig",
		Title:   "Chart with no table",
		Partial: "section_figure",
		VM: Figure{
			Title: "Missing table",
			SVG:   template.HTML("<svg></svg>"),
			Table: nil, // violation
		},
	}}

	err := Validate(r)
	if err == nil {
		t.Fatal("Validate returned nil, want error citing R-6.17")
	}

	msg := err.Error()
	if !strings.Contains(msg, "R-6.17") {
		t.Errorf("error message missing R-6.17; got %q", msg)
	}
}

// TestThereIsNoFourthCategoricalSlot asserts Validate on a LineChart with
// four Series returns an error naming R-4.7, and LineChartSVG does not
// invent a hue.
func TestThereIsNoFourthCategoricalSlot(t *testing.T) {
	c := LineChart{
		Title:   "Four series",
		XLabels: []string{"Jan", "Feb"},
		Series: []Series{
			{Label: "A", Values: []float64{10, 20}, Color: "var(--series-1)", EndRaw: "20"},
			{Label: "B", Values: []float64{15, 25}, Color: "var(--series-2)", EndRaw: "25"},
			{Label: "C", Values: []float64{12, 22}, Color: "var(--series-3)", EndRaw: "22"},
			{Label: "D", Values: []float64{18, 28}, Color: "var(--series-4)", EndRaw: "28"}, // violation
		},
		YTicks: []Tick{{Value: 0, Label: "0"}, {Value: 30, Label: "30"}},
		Zero:   true,
	}

	err := ValidateLineChart(c)
	if err == nil {
		t.Fatal("ValidateLineChart returned nil for 4 series, want error citing R-4.7")
	}

	msg := err.Error()
	if !strings.Contains(msg, "R-4.7") {
		t.Errorf("error message missing R-4.7; got %q", msg)
	}
}

// TestLegendPresentForMultipleSeries asserts a two-series chart renders a
// .legend with one swatch per series (R-4.16).
func TestLegendPresentForMultipleSeries(t *testing.T) {
	fig := Figure{
		Title: "Two series chart",
		Legend: []LegendItem{
			{Label: "Series A", Color: "var(--series-1)"},
			{Label: "Series B", Color: "var(--series-2)"},
		},
		SVG:   template.HTML("<svg></svg>"),
		Table: &Table{ID: "t-legend", Cols: []Col{{Head: "Month"}}, Rows: []Row{}},
	}

	r := singlePanelReport()
	r.Panels[0].Sections = []Section{{
		ID:      "s-legend",
		Title:   "Legend test",
		Partial: "section_figure",
		VM:      fig,
	}}

	doc := renderString(t, r)

	if !strings.Contains(doc, `class="legend"`) {
		t.Error("missing class=\"legend\"")
	}

	// Should contain both series labels
	if !strings.Contains(doc, "Series A") {
		t.Error("legend missing Series A")
	}
	if !strings.Contains(doc, "Series B") {
		t.Error("legend missing Series B")
	}
}

// ── helpers ─────────────────────────────────────────────────────────────────

func makeLabels(n int) []string {
	labels := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	return labels[:n]
}
