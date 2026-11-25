package shared

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"
)

// Comparison carries a delta and its formatted representation. Direction is
// derived from Delta alone, never passed separately, so the sign in Value
// cannot fall out of step with Direction() (see modules.md "KPI row").
type Comparison struct {
	Delta float64 // the raw change; the single source of the sign
	Value string  // formatted from Delta at construction, never set separately
}

// NewComparison creates a Comparison from a delta and a formatter.
// The formatter is called once at construction; Value is never formatted again.
func NewComparison(delta float64, f func(float64) string) Comparison {
	return Comparison{Delta: delta, Value: f(delta)}
}

// Direction returns the sign of the delta: +1, -1, or 0.
// It is a method so it cannot fall out of step with Delta.
func (c Comparison) Direction() int {
	switch {
	case c.Delta > 0:
		return 1
	case c.Delta < 0:
		return -1
	}
	return 0
}

// Scope identifies one panel in a scoped report (R-2.3).
type Scope struct {
	ID    string // "all", "prod", "stg", "int"
	Label string // "All payers", "Production · payer-prod"
}

// MetaPair is one term-value pair in the report metadata block.
type MetaPair struct {
	Term  string
	Value string
}

// Banner is a coloured run-level notice (provenance, warning).
type Banner struct {
	Label string
	Text  string
}

// Section is one band of the report: a heading, an optional lede, and a
// partial fed by a typed view model (R-2.2).
type Section struct {
	ID      string // stable anchor id, e.g. "s-account"
	Title   string
	Note    string // right-aligned header note; basis and ordering, never a count (R-8.1)
	Lede    string
	Partial string // "section_kpis" | "section_table" | "section_figure"
	VM      any    // a concrete struct, never a map (R-2.6)
}

// Panel is one scope's worth of sections, materialised (R-2.3).
// A report with no scope axis emits exactly one Panel with Scope{ID: "all"}
// and the shell then omits the tab strip entirely (R-2.8).
type Panel struct {
	Scope    Scope
	Sections []Section
}

// Report is the top-level view model for the HTML render layer.
//
// Title, Slug, Month, Metric and GeneratedAt are the five figures R-7.12 wants
// at the head of the CSV bundle (report, scope, reporting month, metric,
// generated-at; the scope comes from the panel). They are fields rather than
// MetaPairs because the bundle used to be assembled from whatever <dt>/<dd>
// pairs the masthead happened to carry: a report that omitted "Metric" shipped
// a bundle without one and nothing failed. Validate requires all five, the
// shell emits them as data attributes and publishes them in the masthead, and
// report.js reads the attributes — so the requirement no longer depends on a
// report author remembering a pair.
type Report struct {
	Org   string // "Cloud Financial Operations"
	Title string
	Slug  string // export filename stem, e.g. "costs" (R-7.11)
	Month string // "2026-07", for export filenames (R-7.11)
	// Metric is the measurement basis in prose, e.g. "Net amortized cost".
	Metric string
	// GeneratedAt is the run time, already formatted in UTC (R-1.2, R-8.7).
	GeneratedAt string
	Meta        []MetaPair
	Provenance  *Banner   // nil for a production run; omitted entirely, never empty
	Shared      []Section // sections that do not vary by scope (R-2.9)
	Panels      []Panel
	Footnotes   []string
	SourceJSON  string // the core struct marshalled once, for the JSON export (R-7.3)
}

// The masthead terms the shell writes from the Report's own provenance
// fields. They are constants because three things have to agree on them: the
// masthead, Validate's collision check, and the terms report.js emits in the
// CSV bundle's provenance block.
const (
	MetaTermMonth     = "Reporting month"
	MetaTermMetric    = "Metric"
	MetaTermGenerated = "Generated"
)

// derivedMetaTerms is the set Validate refuses to let a report redefine.
var derivedMetaTerms = []string{MetaTermMonth, MetaTermMetric, MetaTermGenerated}

// metaKey normalises a metadata term for comparison, matching what report.js
// does when it drops a masthead pair it has already emitted.
func metaKey(term string) string { return strings.ToLower(strings.TrimSpace(term)) }

// Validate reports every structural violation it can see, as a joined error:
// the shape of the panels, scopes and sections, and the existence of every
// partial a section names. Task 9 adds the figure and series checks.
func Validate(r Report) error {
	var errs []error

	// The provenance fields (R-7.12). The CSV bundle's first block is built
	// from these, so an empty one is a bundle that quietly omits a MUST.
	for _, f := range []struct{ name, value string }{
		{"Title", r.Title},
		{"Slug", r.Slug},
		{"Month", r.Month},
		{"Metric", r.Metric},
		{"GeneratedAt", r.GeneratedAt},
	} {
		if strings.TrimSpace(f.value) == "" {
			errs = append(errs, fmt.Errorf("report %s is empty (R-7.12)", f.name))
		}
	}

	// A Meta pair may not restate a term the shell derives from those fields.
	// The masthead would then carry two values for one term — the derived one
	// and the report's — while the CSV bundle, which dedupes, carries only the
	// derived one. That is exactly the disagreement between the page and its
	// export that first-class provenance fields exist to prevent.
	derived := make(map[string]string, len(derivedMetaTerms))
	for _, term := range derivedMetaTerms {
		derived[metaKey(term)] = term
	}
	for _, p := range r.Meta {
		if term, ok := derived[metaKey(p.Term)]; ok {
			errs = append(errs, fmt.Errorf(
				"report Meta restates %q, which the shell derives from the report's own fields (R-7.12)", term))
		}
	}

	// A report must have at least one panel (R-2.8).
	if len(r.Panels) == 0 {
		errs = append(errs, errors.New("report has zero panels"))
	}

	// Check all panels (scoped sections + shared sections).
	// Copy r.Shared to avoid slice aliasing.
	allSections := append([]Section{}, r.Shared...)
	for _, panel := range r.Panels {
		allSections = append(allSections, panel.Sections...)
	}

	// A scope ID is structural: the shell interpolates it into the panel
	// element id ("panel-<scope>") and, when there is more than one panel,
	// into every section anchor ("<scope>-<section>"). An id that is empty,
	// repeated or carrying whitespace produces the duplicate and unreachable
	// anchors the namespacing rule exists to prevent (R-2.3, R-10.2).
	seenScopes := make(map[string]bool)
	for pi, panel := range r.Panels {
		switch id := panel.Scope.ID; {
		case id == "":
			errs = append(errs, fmt.Errorf("panel %d scope %q has empty ID", pi, panel.Scope.Label))
		case strings.ContainsFunc(id, unicode.IsSpace):
			errs = append(errs, fmt.Errorf("panel %d scope ID %q contains whitespace", pi, id))
		case seenScopes[id]:
			errs = append(errs, fmt.Errorf("panel %d has duplicate scope ID %q", pi, id))
		}
		seenScopes[panel.Scope.ID] = true
	}

	// Track IDs within each panel to detect duplicates.
	for pi, panel := range r.Panels {
		seen := make(map[string]bool)
		for _, s := range panel.Sections {
			if s.ID == "" {
				errs = append(errs, fmt.Errorf("panel %d section %q has empty ID", pi, s.Title))
			}
			if seen[s.ID] {
				errs = append(errs, fmt.Errorf("panel %d has duplicate section ID %q", pi, s.ID))
			}
			seen[s.ID] = true
		}
	}

	// Check shared sections for empty IDs and duplicates.
	seen := make(map[string]bool)
	for _, s := range r.Shared {
		if s.ID == "" {
			errs = append(errs, fmt.Errorf("shared section %q has empty ID", s.Title))
		}
		if seen[s.ID] {
			errs = append(errs, fmt.Errorf("shared section has duplicate ID %q", s.ID))
		}
		seen[s.ID] = true
	}

	// Check all sections for map VMs (R-2.6) and for a partial that exists.
	// Also check Figure VMs for a nil Table (R-6.17).
	for _, s := range allSections {
		if s.VM != nil && reflect.ValueOf(s.VM).Kind() == reflect.Map {
			errs = append(errs, fmt.Errorf("section %q VM is a map (R-2.6)", s.ID))
		}
		// A Partial must name a template in the parsed set (R-2.5). The set
		// is asked directly, so there is no registry to keep in step with it.
		// An empty Partial is valid: the band renders its heading and lede
		// and no body.
		if s.Partial != "" && templates.Lookup(s.Partial) == nil {
			errs = append(errs, fmt.Errorf("section %q names undefined partial %q (R-2.5)", s.ID, s.Partial))
		}

		// A Figure must carry a Table (R-6.17): every chart must be accompanied
		// by a table carrying the same numbers, as the accessibility fallback
		// and the required relief for any contrast warning.
		//
		// A Figure may arrive by value or by pointer. html/template
		// dereferences a *Figure and renders it exactly the same, so a report
		// writing VM: &shared.Figure{…} would otherwise get neither the nil
		// table check nor ValidateLineChart, and a chart with four series
		// would render happily. The type switch is the whole of the
		// difference, so it is made here rather than at every use.
		fig, ok := s.VM.(Figure)
		if p, isPtr := s.VM.(*Figure); isPtr && p != nil {
			fig, ok = *p, true
		}
		if ok {
			if fig.Table == nil {
				errs = append(errs, fmt.Errorf("section %q Figure has nil Table (R-6.17)", s.ID))
			}
			// Validate the LineChart if present. A nil Chart, or one whose series
			// have no points, renders the table alone (the no-data path). This is
			// what makes ValidateLineChart reachable: Validate(Report) can walk
			// each Figure, see its Chart, and enforce R-4.7 (no fourth categorical
			// slot).
			if fig.Chart != nil {
				if err := ValidateLineChart(*fig.Chart); err != nil {
					errs = append(errs, fmt.Errorf("section %q %w", s.ID, err))
				}
			}
		}
	}

	return errors.Join(errs...)
}
