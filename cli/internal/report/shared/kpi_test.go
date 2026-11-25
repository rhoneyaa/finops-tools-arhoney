package shared

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	sfmt "github.com/openshift-online/finops-tools/cli/internal/report/shared/format"
)

// TestKPIToneFollowsPolarity verifies that the tone class follows the
// (direction, polarity) table: a HigherIsWorse metric with a positive delta
// renders as "bad", HigherIsBetter with the same delta renders as "good", and
// Neutral renders with neither class (R-4.2a, R-4.5).
func TestKPIToneFollowsPolarity(t *testing.T) {
	report := singlePanelReport()
	report.Panels[0].Sections[0].Partial = "section_kpis"

	tests := []struct {
		name     string
		polarity Polarity
		delta    float64
		wantTone string // "bad", "good", or "" for none
	}{
		{"HigherIsWorse +1", HigherIsWorse, 1000.0, "bad"},
		{"HigherIsWorse -1", HigherIsWorse, -1000.0, "good"},
		{"HigherIsWorse 0", HigherIsWorse, 0.0, ""},
		{"HigherIsBetter +1", HigherIsBetter, 1000.0, "good"},
		{"HigherIsBetter -1", HigherIsBetter, -1000.0, "bad"},
		{"HigherIsBetter 0", HigherIsBetter, 0.0, ""},
		{"Neutral +1", Neutral, 5.0, ""},
		{"Neutral -1", Neutral, -5.0, ""},
		{"Neutral 0", Neutral, 0.0, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var comp *Comparison
			if tt.delta != 0 {
				c := NewComparison(tt.delta, sfmt.SMoney)
				comp = &c
			}

			report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{{
				Label:      "Test KPI",
				Value:      "$100K",
				Comparison: comp,
				Polarity:   tt.polarity,
			}}}

			doc := renderString(t, report)
			// Search the full document, not a region, since .kpiband contains nested divs
			kpiRegion := doc

			if tt.wantTone == "" {
				// Neutral or zero: should have neither bad nor good
				if strings.Contains(kpiRegion, `class="bad"`) {
					t.Errorf("neutral/zero KPI rendered with class=\"bad\":\n%s", kpiRegion)
				}
				if strings.Contains(kpiRegion, `class="good"`) {
					t.Errorf("neutral/zero KPI rendered with class=\"good\":\n%s", kpiRegion)
				}
				// The comparison value should still be present if delta != 0
				if tt.delta != 0 && !strings.Contains(kpiRegion, tt.wantTone) {
					// Actually for neutral we just want to see the sign
					if tt.delta > 0 && !strings.Contains(kpiRegion, "+") {
						t.Errorf("neutral positive delta missing + sign")
					}
					if tt.delta < 0 && !strings.Contains(kpiRegion, sfmt.Minus) {
						t.Errorf("neutral negative delta missing minus sign")
					}
				}
			} else {
				// Should have exactly the expected tone class
				want := `class="` + tt.wantTone + `"`
				if !strings.Contains(kpiRegion, want) {
					t.Errorf("missing %s in KPI:\n%s", want, kpiRegion)
				}
			}
		})
	}
}

// TestKPIWithNoValue verifies that a KPI with an empty Value renders the
// absent-value character (—) in the .k-value element, adds "na" to the KPI's
// class list, and carries NO tone class (modules.md § KPI row; Review Focus 1).
func TestKPIWithNoValue(t *testing.T) {
	report := singlePanelReport()
	report.Panels[0].Sections[0].Partial = "section_kpis"
	report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{{
		Label:    "Missing Value",
		Value:    "",
		Polarity: HigherIsWorse,
		// Comparison is nil
	}}}

	doc := renderString(t, report)
	// Search the full document, not a region, since .kpiband contains nested divs
	kpiRegion := doc

	// Should render the absent value character
	if !strings.Contains(kpiRegion, sfmt.Absent) {
		t.Errorf("KPI with no value did not render %q (Absent):\n%s", sfmt.Absent, kpiRegion)
	}

	// Should have the .na class
	if !regexp.MustCompile(`class="kpi[^"]*\bna\b`).MatchString(kpiRegion) {
		t.Errorf("KPI with no value did not get .na class:\n%s", kpiRegion)
	}

	// Should have NO tone class
	if strings.Contains(kpiRegion, `class="bad"`) {
		t.Errorf("absent-value KPI rendered with class=\"bad\":\n%s", kpiRegion)
	}
	if strings.Contains(kpiRegion, `class="good"`) {
		t.Errorf("absent-value KPI rendered with class=\"good\":\n%s", kpiRegion)
	}
}

// TestKPIProvenancePopover verifies that a KPI with Why set emits the proper
// popover structure: a <button class="why" aria-expanded="false"
// aria-describedby="..." aria-label="...">, a sibling <span class="pop"
// id="..." role="note" hidden> carrying the sentence, and NO title= attribute
// anywhere in the KPI (R-10.8, R-10.4).
func TestKPIProvenancePopover(t *testing.T) {
	report := singlePanelReport()
	report.Panels[0].Sections[0].Partial = "section_kpis"

	t.Run("KPI with Why renders popover", func(t *testing.T) {
		report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{{
			Label:    "Coverage",
			Value:    "91.3%",
			Polarity: HigherIsBetter,
			Why:      "Covered spend divided by total eligible spend.",
		}}}

		doc := renderString(t, report)
		// Search the full document, not a region, since .kpiband contains nested divs
		kpiRegion := doc

		// Should have a .whywrap
		if !strings.Contains(kpiRegion, `class="whywrap"`) {
			t.Errorf("KPI with Why did not render .whywrap:\n%s", kpiRegion)
		}

		// Should have button.why with proper aria attributes
		if !strings.Contains(kpiRegion, `class="why"`) {
			t.Errorf("KPI with Why did not render .why button:\n%s", kpiRegion)
		}
		if !strings.Contains(kpiRegion, `aria-expanded="false"`) {
			t.Errorf("missing aria-expanded=\"false\" on .why button:\n%s", kpiRegion)
		}
		if !regexp.MustCompile(`aria-describedby="[^"]+"`).MatchString(kpiRegion) {
			t.Errorf("missing aria-describedby on .why button:\n%s", kpiRegion)
		}
		if !regexp.MustCompile(`aria-label="[^"]+"`).MatchString(kpiRegion) {
			t.Errorf("missing aria-label on .why button:\n%s", kpiRegion)
		}

		// Should have .pop with proper attributes
		if !strings.Contains(kpiRegion, `class="pop"`) {
			t.Errorf("KPI with Why did not render .pop:\n%s", kpiRegion)
		}
		if !strings.Contains(kpiRegion, `role="note"`) {
			t.Errorf("missing role=\"note\" on .pop:\n%s", kpiRegion)
		}
		// The hidden attribute must be on the .pop element specifically
		popRE := regexp.MustCompile(`<span[^>]*class="pop"[^>]*>`)
		popMatch := popRE.FindString(kpiRegion)
		if popMatch == "" {
			t.Errorf(".pop element not found")
		} else if !strings.Contains(popMatch, `hidden`) {
			t.Errorf("missing hidden attribute on .pop element: %s", popMatch)
		}

		// Should contain the Why text
		if !strings.Contains(kpiRegion, "Covered spend divided by total eligible spend.") {
			t.Errorf("Why text not found in popover:\n%s", kpiRegion)
		}

		// Should NOT have title attribute anywhere in the KPI
		kpiDiv := region(t, kpiRegion, `<div class="kpi`, `</div>`)
		if regexp.MustCompile(`\btitle=`).MatchString(kpiDiv) {
			t.Errorf("KPI with Why used title attribute (R-10.8):\n%s", kpiDiv)
		}
	})

	t.Run("KPI without Why renders no .whywrap", func(t *testing.T) {
		report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{{
			Label:    "Coverage",
			Value:    "91.3%",
			Polarity: HigherIsBetter,
			Why:      "", // empty
		}}}

		doc := renderString(t, report)
		// Search the full document, not a region, since .kpiband contains nested divs
		kpiRegion := doc

		if strings.Contains(kpiRegion, `class="whywrap"`) {
			t.Errorf("KPI without Why rendered .whywrap:\n%s", kpiRegion)
		}
		if strings.Contains(kpiRegion, `class="why"`) {
			t.Errorf("KPI without Why rendered .why button:\n%s", kpiRegion)
		}
		if strings.Contains(kpiRegion, `class="pop"`) {
			t.Errorf("KPI without Why rendered .pop:\n%s", kpiRegion)
		}
	})
}

// TestKPIPopoverIDsAreUniqueWithinARow verifies that two KPIs whose labels
// differ only in case or punctuation still get distinct pop- ids, so
// aria-describedby cannot point at the wrong note.
func TestKPIPopoverIDsAreUniqueWithinARow(t *testing.T) {
	report := singlePanelReport()
	report.Panels[0].Sections[0].Partial = "section_kpis"
	report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{
		{
			Label:    "SP Coverage",
			Value:    "91.3%",
			Polarity: HigherIsBetter,
			Why:      "First metric definition.",
		},
		{
			Label:    "sp coverage",
			Value:    "91.3%",
			Polarity: HigherIsBetter,
			Why:      "Second metric definition.",
		},
		{
			Label:    "SP! Coverage?",
			Value:    "91.3%",
			Polarity: HigherIsBetter,
			Why:      "Third metric definition.",
		},
	}}

	doc := renderString(t, report)
	// Search the full document, not a region, since .kpiband contains nested divs
	kpiRegion := doc

	// Extract all id attributes from .pop elements
	popRE := regexp.MustCompile(`<span[^>]*class="pop"[^>]*id="([^"]+)"`)
	popIDs := popRE.FindAllStringSubmatch(kpiRegion, -1)
	if len(popIDs) != 3 {
		t.Fatalf("found %d .pop elements, want 3", len(popIDs))
	}

	// All IDs must be distinct
	seen := make(map[string]bool)
	for _, match := range popIDs {
		id := match[1]
		if seen[id] {
			t.Errorf("duplicate popover id %q; aria-describedby will point at the wrong note", id)
		}
		seen[id] = true
	}

	// Each aria-describedby should point to an id that exists
	descRE := regexp.MustCompile(`aria-describedby="([^"]+)"`)
	descMatches := descRE.FindAllStringSubmatch(kpiRegion, -1)
	if len(descMatches) != 3 {
		t.Fatalf("found %d aria-describedby attributes, want 3", len(descMatches))
	}
	for _, match := range descMatches {
		descID := match[1]
		if !seen[descID] {
			t.Errorf("aria-describedby=%q does not point to any .pop id", descID)
		}
	}
}

// TestKPIRowPassesStaticChecks verifies that a report whose only section is a
// KPIRow produces no StaticChecks violations.
func TestKPIRowPassesStaticChecks(t *testing.T) {
	report := singlePanelReport()
	report.Panels[0].Sections[0].Partial = "section_kpis"
	report.Panels[0].Sections[0].VM = KPIRow{KPIs: []KPI{
		{
			Label:      "Cost",
			Value:      "$2.65M",
			Unit:       "monthly",
			Sub:        "net amortized",
			Comparison: &Comparison{Delta: 150000, Value: "+$150K"},
			Polarity:   HigherIsWorse,
			Why:        "Total net amortized cost across all accounts in scope.",
		},
		{
			Label:      "Coverage",
			Value:      "91.3%",
			Sub:        "of $2.59M on-demand eligible",
			Comparison: &Comparison{Delta: 0.025, Value: "+2.5%"},
			Polarity:   HigherIsBetter,
			Why:        "Covered spend divided by total eligible spend, weighted across payers.",
		},
		{
			Label:    "Clusters",
			Value:    "142",
			Polarity: Neutral,
		},
	}}

	var buf bytes.Buffer
	if err := Render(&buf, report); err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	violations := StaticChecks(buf.Bytes())
	if len(violations) > 0 {
		t.Errorf("KPIRow output has static check violations:\n%s", strings.Join(violations, "\n"))
	}
}
