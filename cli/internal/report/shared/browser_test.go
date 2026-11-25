package shared

import (
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	sfmt "github.com/openshift-online/finops-tools/cli/internal/report/shared/format"
)

// TestBrowserVerification drives the generated report in headless Chrome and
// checks verification.md § 4 and § 6 against it.
//
// Roughly half of report.js is DOM-bound — the row cap, sorting, filtering,
// the grid walk's DOM adapter, the clipboard fallback, the scope tabs and the
// print listeners — and none of it can be reached from the Node unit tests,
// which deliberately cover only the parts that can be decided without a
// document. This file is the only thing that runs the other half.
//
// Gating is the way Go gates slow tests: -short skips it, and a machine with
// no Chrome skips it with the reason printed. There is no environment
// variable and no Makefile target, because a check that has to be remembered
// is a check that stops running.

// ── the fixture ─────────────────────────────────────────────────────────────

// The fixture is a costs-shaped report built directly as a shared.Report.
//
// It cannot be produced by report.RenderCostsHTML: cli/internal/report imports
// this package, so a test inside it cannot import that one. Building it here
// is also the only way to get the shapes the assertions need, three of which
// the costs conversion does not emit at all — a spanned table body (R-7.4), a
// bar-only cell (R-7.8) and a placeholder in a numeric column (R-7.7) — plus
// the second scope R-11.5 needs. A fixture missing those makes the assertions
// pass vacuously, which is worse than not running them.
const (
	browserCap      = 12 // Table.RowCap on the capped tables, matching costsRowCap
	browserMonth    = "2026-07"
	browserSlug     = "costs"
	browserScopeAll = "All accounts"
	browserScopePrd = "Production payers"

	// bigTableID is the over-cap, filterable, sortable table every export and
	// sort assertion runs against.
	bigTableID = "cost-by-account"
	// smallTableID is the under-cap table 4.2 runs against.
	smallTableID = "small-table"
	// spanTableID is the table whose body uses rowspan (R-7.4, R-6.13).
	spanTableID = "spanned"
	// prodTableID is the second scope's table. Table ids are not namespaced by
	// scope, so the two panels cannot share one without producing duplicate
	// element ids — which StaticChecks rejects.
	prodTableID = "cost-by-account-prod"

	// markerAll and markerProd are grep handles: one row that exists only in
	// the "all" panel and one that exists only in the "prod" panel, so a PDF
	// or an export can be asked which scopes it carries.
	markerAll  = "zzmarker-all-scope"
	markerProd = "zzmarker-prod-scope"

	// The two filter terms probe.js types. They are constants here because the
	// assertions below are written against what they match, and because the
	// fixture's row names have to keep matching them.
	//
	// filterTerm matches 15 of the 20 rows in the big table: more than the cap,
	// so applyCap has to re-cap on the filtered set rather than drop the cap.
	// spanFilterTerm matches only the second row of the spanned table, whose
	// Plan cell belongs to the row above it — the row the filter removes.
	filterTerm      = "ops"
	filterTermHits  = 15
	spanFilterTerm  = "acct-b"
	formulaAccount  = "=platform-eng" // R-7.14: must export as '=platform-eng
	absentAccount   = "absent-metrics"
	rankedAccount   = "Amazon EC2" // carries a rank badge the export must strip
	negativeAccount = markerAll    // the row whose amount and change are negative
)

// bigRow is one row of the big table. The fields that matter to an assertion
// are named for it.
type bigRow struct {
	name   string
	amount float64
	absent bool    // Amount renders as the placeholder dash, not a figure
	change float64 // the sort key; distinct per row and never zero
	rank   string  // a rank badge, stripped from the export (R-7.8)
	twist  bool    // the key cell carries a disclosure button
	sub    string  // non-empty: a tr.sub follows this row carrying this text
}

// browserBigRows is the big table's data. Fifteen names carry filterTerm; the
// five that do not are the deliberately awkward ones.
var browserBigRows = []bigRow{
	{name: "acct-01-ops", amount: 90000, change: 1.2},
	{name: "acct-02-ops", amount: 85000, change: -3.4},
	{name: "acct-03-ops", amount: 80000, change: 5.6, twist: true, sub: "sub-detail-alpha"},
	{name: "acct-04-ops", amount: 75000, change: 2.1},
	{name: "acct-05-ops", amount: 70000, change: -0.5},
	{name: "acct-06-ops", amount: 65000, change: 7.8},
	{name: "acct-07-ops", amount: 60000, change: 3.3},
	{name: "acct-08-ops", amount: 55000, change: -6.6},
	{name: "acct-09-ops", amount: 50000, change: 9.9},
	{name: "acct-10-ops", amount: 45000, change: 4.4},
	{name: "acct-11-ops", amount: 40000, change: -8.8},
	{name: "acct-12-ops", amount: 35000, change: 11.1},
	{name: "acct-13-ops", amount: 30000, change: -12.2},
	{name: "acct-14-ops", amount: 25000, change: 13.3},
	{name: "acct-15-ops", amount: 20000, change: -14.4},
	{name: formulaAccount, amount: 18000, change: 6.1},
	{name: markerAll, amount: -1204, change: -2.7, sub: "sub-detail-beta"},
	{name: absentAccount, absent: true, change: 0.9},
	{name: "bar-only-row", amount: 12000, change: -1.1},
	{name: rankedAccount, amount: 9000, change: 15.5, rank: "01"},
}

// browserBigTotal is the figure the pinned total row carries.
func browserBigTotal() float64 {
	var t float64
	for _, r := range browserBigRows {
		if !r.absent {
			t += r.amount
		}
	}
	return t
}

// bigTable builds the over-cap table. Every row carries a bar-only cell so the
// data-x branch of cellValue is reached whichever row an assertion picks, and
// the bar's value is the row's ordinal so it cannot be confused with any other
// figure in the row.
func bigTable() Table {
	total := browserBigTotal()
	t := Table{
		ID:      bigTableID,
		Name:    bigTableID,
		Cols:    []Col{{Head: "Account"}, {Head: "Amount", Numeric: true}, {Head: "Share", Numeric: true}, {Head: "Trend"}, {Head: "Change", Numeric: true}},
		Caption: "Net amortized cost by linked account · ranked by spend.",
		RowCap:  browserCap,
		Zebra:   true,
		Filter:  &Filter{Placeholder: "Filter accounts…", Noun: "accounts"},
	}
	for i, r := range browserBigRows {
		key := Key(r.name)
		if r.rank != "" {
			key.Rank = r.rank
		}
		if r.twist {
			//nolint:gosec // the label is a constant in this test fixture
			key = Cell{Class: "k", HTML: template.HTML(
				`<button class="twist" type="button" aria-expanded="false" aria-label="Toggle detail">▸</button>` +
					template.HTMLEscapeString(r.name))}
		}

		amount := Num(sfmt.Amount(r.amount))
		share := ShareBarCell(r.amount, total, sfmt.Pct(r.amount/total*100, 1))
		if r.absent {
			amount = Num(sfmt.Absent)
			share = Num(sfmt.Absent)
		}

		t.Rows = append(t.Rows, Row{Cells: []Cell{
			key,
			amount,
			share,
			BarOnlyCell(float64(i+1), 20),
			Num(sfmt.Pct(r.change, 1)),
		}})
		if r.sub != "" {
			t.Rows = append(t.Rows, Row{Kind: RowSub, Cells: []Cell{
				Quiet(r.sub), Quiet(""), Quiet(""), Quiet(""), Quiet(""),
			}})
		}
	}
	// The total's Change is larger than every row's on purpose. The sort
	// finishes descending, so a total row that was sorted instead of pinned
	// would come out FIRST and the "pinned last" assertion would catch it. An
	// empty cell there sorts unpredictably against numbers and happened to
	// land last anyway, which made the assertion pass against a sort with the
	// pinning removed.
	t.Rows = append(t.Rows, Row{Kind: RowTotal, Cells: []Cell{
		Key("Total"), Num(sfmt.Amount(total)), Num(sfmt.Pct(100, 1)), {}, Num(sfmt.Pct(99.9, 1)),
	}})
	return t
}

// smallTable is under its cap, so the script must leave the scroller alone:
// no max-height and no tabindex (R-6.6, R-6.9).
func smallTable() Table {
	t := Table{
		ID:      smallTableID,
		Name:    smallTableID,
		Cols:    []Col{{Head: "Region"}, {Head: "Amount", Numeric: true}},
		Caption: "Four rows against a cap of twelve — the scroller must not be touched.",
		RowCap:  browserCap,
		Zebra:   true,
	}
	for i, name := range []string{"us-east-1", "us-west-2", "eu-west-1", "ap-south-1"} {
		t.Rows = append(t.Rows, Row{Cells: []Cell{
			Key(name), Num(sfmt.Amount(float64(1000 * (i + 1)))),
		}})
	}
	return t
}

// spanTable is the one table whose body uses rowspan. costs emits none, and
// R-7.4 records an observed defect in exactly this grid walk: a spanned cell
// leaves later rows short, and mapping cells straight across shifts every
// value in them one column left.
func spanTable() Table {
	return Table{
		ID:      spanTableID,
		Name:    spanTableID,
		Cols:    []Col{{Head: "Plan"}, {Head: "Account"}, {Head: "Commitment", Numeric: true}, {Head: "Utilisation", Numeric: true}},
		Caption: "Two plans across five accounts — the Plan column spans its rows.",
		Filter:  &Filter{Placeholder: "Filter lines…", Noun: "lines"},
		Rows: []Row{
			{Cells: []Cell{{Text: "sp-alpha", Class: "k", RowSpan: 3}, Key("acct-a"), Num("$1,000"), Num("91.0%")}},
			{Cells: []Cell{Key("acct-b"), Num("$2,000"), Num("82.0%")}},
			{Cells: []Cell{Key("acct-c"), Num("$3,000"), Num("73.0%")}},
			{Cells: []Cell{{Text: "sp-beta", Class: "k", RowSpan: 2}, Key("acct-d"), Num("$4,000"), Num("64.0%")}},
			{Cells: []Cell{Key("acct-e"), Num("$5,000"), Num("55.0%")}},
		},
	}
}

// prodTable is the second scope's table: over its cap, so revealing the panel
// has to measure it (the cap cannot be applied while the panel is hidden).
func prodTable() Table {
	t := Table{
		ID:      prodTableID,
		Name:    bigTableID, // the export filename stem is the same; the scope is in the base
		Cols:    []Col{{Head: "Account"}, {Head: "Amount", Numeric: true}},
		Caption: "Linked accounts under the second scope.",
		RowCap:  browserCap,
		Zebra:   true,
		Filter:  &Filter{Placeholder: "Filter accounts…", Noun: "accounts"},
	}
	for i := 1; i <= 15; i++ {
		t.Rows = append(t.Rows, Row{Cells: []Cell{
			Key(fmt.Sprintf("prod-%02d-ops", i)), Num(sfmt.Amount(float64(1000 * i))),
		}})
	}
	t.Rows = append(t.Rows, Row{Cells: []Cell{
		Key(markerProd), Num(sfmt.Amount(-99)),
	}})
	return t
}

// dailyFigureFixture gives the report an SVG, so 4.20 can ask whether figures
// survive with JavaScript off.
func dailyFigureFixture() Figure {
	t := Table{
		ID:      "daily",
		Name:    "daily",
		Cols:    []Col{{Head: "Date"}, {Head: "Amount", Numeric: true}},
		Caption: "Net amortized cost by day.",
		RowCap:  browserCap,
		Zebra:   true,
	}
	values := make([]float64, 0, 14)
	labels := make([]string, 0, 14)
	for i := 1; i <= 14; i++ {
		v := float64(1000 + 100*i)
		date := fmt.Sprintf("2026-07-%02d", i)
		t.Rows = append(t.Rows, Row{Cells: []Cell{Key(date), Num(sfmt.Amount(v))}})
		values = append(values, v)
		labels = append(labels, date)
	}
	return Figure{
		Title: "Daily net amortized cost",
		Cap:   "The y-axis starts at zero.",
		Table: &t,
		Chart: &LineChart{
			Title:   "Daily net amortized cost for 2026-07-01 – 2026-07-14",
			XLabels: labels,
			Series:  []Series{{Label: "Daily cost", Values: values, EndRaw: sfmt.Amount(values[len(values)-1])}},
			YTicks:  []Tick{{Value: 0, Label: sfmt.AmountCompact(0)}, {Value: 2400, Label: sfmt.AmountCompact(2400)}},
			Zero:    true,
		},
	}
}

// browserReport is the whole fixture: two scopes, four tables, one figure.
func browserReport() Report {
	return Report{
		Org:         "Cloud Financial Operations",
		Title:       "Costs Report",
		Slug:        browserSlug,
		Month:       browserMonth,
		Metric:      "Net amortized cost",
		GeneratedAt: "2026-07-02 00:00:00 UTC",
		Meta:        []MetaPair{{Term: "Window", Value: "2026-07-01 – 2026-07-31"}},
		Panels: []Panel{
			{
				Scope: Scope{ID: "all", Label: browserScopeAll},
				Sections: []Section{
					{
						ID: "s-totals", Title: "Summary", Note: "Net amortized cost · whole window",
						Partial: "section_kpis",
						VM: KPIRow{KPIs: []KPI{
							{Label: "Total net amortized cost", Value: sfmt.Amount(browserBigTotal()), Sub: "2026-07-01 – 2026-07-31", Polarity: HigherIsWorse, Why: "The total Cost Explorer returns for the window."},
							{Label: "Linked accounts", Value: sfmt.Count(float64(len(browserBigRows))), Polarity: Neutral, Why: "Linked accounts with spend in the window."},
						}},
					},
					{ID: "s-account", Title: "Cost by account", Note: "Linked accounts · ranked by spend", Partial: "section_table", VM: bigTable()},
					{ID: "s-region", Title: "Cost by region", Note: "Regions · ranked by spend", Partial: "section_table", VM: smallTable()},
					{ID: "s-plans", Title: "Savings plan utilisation", Note: "Plans · by account", Partial: "section_table", VM: spanTable()},
					{ID: "s-daily", Title: "Daily cost", Note: "Net amortized cost · by day", Partial: "section_figure", VM: dailyFigureFixture()},
				},
			},
			{
				Scope: Scope{ID: "prod", Label: browserScopePrd},
				Sections: []Section{
					{ID: "s-account", Title: "Cost by account", Note: "Linked accounts · ranked by spend", Partial: "section_table", VM: prodTable()},
				},
			},
		},
		Footnotes:  []string{"Figures are AWS Cost Explorer net amortized cost, in US dollars."},
		SourceJSON: `{"total":` + strconv.FormatFloat(browserBigTotal(), 'f', 2, 64) + `,"accounts":["` + formulaAccount + `","` + markerAll + `"]}`,
	}
}

// expected shapes, derived from the fixture so they cannot drift from it.
func bigDataRowCount() int { return len(browserBigRows) }

func bigSubRowCount() int {
	n := 0
	for _, r := range browserBigRows {
		if r.sub != "" {
			n++
		}
	}
	return n
}

// ── Chrome ──────────────────────────────────────────────────────────────────

// chromeNames is the search order on PATH. The macOS application bundle is the
// last resort, after every name a package manager would install.
var chromeNames = []string{"google-chrome", "chromium", "chrome"}

// macChromeBundle is where a macOS install puts the binary. It is the one
// absolute path in this file and it is a fixed system location, not a property
// of any particular machine.
const macChromeBundle = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

// findChrome resolves a Chrome binary, or reports that there is none.
func findChrome() (string, bool) {
	for _, name := range chromeNames {
		if p, err := exec.LookPath(name); err == nil {
			return p, true
		}
	}
	if fi, err := os.Stat(macChromeBundle); err == nil && !fi.IsDir() {
		return macChromeBundle, true
	}
	return "", false
}

// runChrome runs one headless Chrome invocation and returns its stdout.
func runChrome(t *testing.T, bin, profile string, args ...string) string {
	t.Helper()
	base := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--user-data-dir=" + profile,
	}
	cmd := exec.Command(bin, append(base, args...)...) //nolint:gosec // bin is resolved by findChrome
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start chrome: %v", err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("chrome %v: %v\nstderr:\n%s", args, err, tail(errOut.String()))
		}
	case <-time.After(90 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("chrome %v timed out after 90s\nstderr:\n%s", args, tail(errOut.String()))
	}
	return out.String()
}

func tail(s string) string {
	if len(s) > 4000 {
		return "…" + s[len(s)-4000:]
	}
	return s
}

// ── the probe page ──────────────────────────────────────────────────────────

// probeStub runs before the report's own script. It records uncaught errors
// and console.error calls, keeps every Blob handed to URL.createObjectURL so
// the probe can read the exported bytes back, intercepts the download anchor's
// click instead of letting the browser navigate, and stands in for
// document.execCommand, which is the clipboard path a file:// report takes.
const probeStub = `(function () {
  'use strict';
  var P = window.__probe = { errors: [], downloads: [], execCalls: [], blobs: {} };

  window.addEventListener('error', function (e) {
    P.errors.push('uncaught: ' + (e.message || e.type) + ' @ ' + (e.filename || '?') + ':' + (e.lineno || 0));
  });
  window.addEventListener('unhandledrejection', function (e) {
    P.errors.push('unhandled rejection: ' + String(e.reason));
  });
  var realError = console.error.bind(console);
  console.error = function () {
    P.errors.push('console.error: ' + Array.prototype.join.call(arguments, ' '));
    realError.apply(console, arguments);
  };

  var n = 0;
  URL.createObjectURL = function (blob) {
    var url = 'blob:probe/' + (++n);
    P.blobs[url] = blob;
    return url;
  };
  URL.revokeObjectURL = function () {};

  var realClick = HTMLAnchorElement.prototype.click;
  HTMLAnchorElement.prototype.click = function () {
    if (this.hasAttribute('download')) {
      P.downloads.push({ name: this.getAttribute('download'), url: this.getAttribute('href') });
      return;
    }
    return realClick.apply(this, arguments);
  };

  document.execCommand = function (cmd) {
    var ta = document.querySelector('textarea');
    P.execCalls.push({ cmd: cmd, text: ta ? ta.value : null });
    return true;
  };
})();
`

// probePage splices the two scripts around the report: the stub immediately
// after <body>, which is before the report's own <script> at the end of it,
// and the probe immediately before </body>, which is after it.
func probePage(t *testing.T, reportHTML string) string {
	t.Helper()
	page, ok := replaceOnce(reportHTML, "<body>", "<body>\n<script src=\"stub.js\"></script>")
	if !ok {
		t.Fatal("probe page: no <body> in the rendered report")
	}
	page, ok = replaceOnce(page, "</body>", "<script src=\"probe.js\"></script>\n</body>")
	if !ok {
		t.Fatal("probe page: no </body> in the rendered report")
	}
	return page
}

func replaceOnce(s, old, repl string) (string, bool) {
	if !strings.Contains(s, old) {
		return s, false
	}
	return strings.Replace(s, old, repl, 1), true
}

// ── the probe's results ─────────────────────────────────────────────────────

type frameFacts struct {
	ID         string   `json:"id"`
	MaxHeight  string   `json:"maxHeight"`
	TabIndex   *string  `json:"tabindex"`
	CapClass   bool     `json:"capClass"`
	Clips      bool     `json:"clips"`
	BodyRows   int      `json:"bodyRows"`
	DataRows   int      `json:"dataRows"`
	SubRows    int      `json:"subRows"`
	TotRows    int      `json:"totRows"`
	Visible    int      `json:"visible"`
	RowsNote   string   `json:"rowsNote"`
	FoldAtRow  *float64 `json:"foldAtRow"`  // scroller bottom − first hidden row's top
	FullyShown *int     `json:"fullyShown"` // visible data rows entirely above the fold
}

// subFacts is one disclosure row's visibility and its parent's, under a
// filter. A tr.sub travels with the row above it, so the two must agree.
type subFacts struct {
	Hidden       bool `json:"hidden"`
	ParentHidden bool `json:"parentHidden"`
}

type exportFacts struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Bytes   []int  `json:"bytes"`
	Size    int    `json:"size"`
	Text    string `json:"text"`
	Missing bool   `json:"missing"`
	NoBlob  bool   `json:"noblob"`
}

type probeResults struct {
	Stage  string   `json:"stage"`
	Fatal  string   `json:"fatal"`
	Errors []string `json:"errors"`

	Chars struct {
		Minus  bool `json:"minus"`
		Middot bool `json:"middot"`
		Emdash bool `json:"emdash"`
	} `json:"chars"`

	Load map[string]frameFacts `json:"load"`

	Head struct {
		Position          string `json:"position"`
		BoxShadow         string `json:"boxShadow"`
		BorderBottomWidth string `json:"borderBottomWidth"`
	} `json:"head"`

	Caption struct {
		OutsideScroller bool   `json:"outsideScroller"`
		DescribedBy     string `json:"describedby"`
		CaptionID       string `json:"captionId"`
	} `json:"caption"`

	Why struct {
		Found                     bool   `json:"found"`
		Count                     int    `json:"count"`
		Title                     string `json:"title"`
		DescribedBy               string `json:"describedby"`
		PopID                     string `json:"popId"`
		PopPosition               string `json:"popPosition"`
		PopWidth                  string `json:"popWidth"`
		WrapDisplay               string `json:"wrapDisplay"`
		HiddenOnLoad              bool   `json:"hiddenOnLoad"`
		ExpandedOnLoad            string `json:"expandedOnLoad"`
		HiddenAfterClick          bool   `json:"hiddenAfterClick"`
		ExpandedAfterClick        string `json:"expandedAfterClick"`
		DisplayAfterClick         string `json:"displayAfterClick"`
		TextAfterClick            string `json:"textAfterClick"`
		HiddenAfterSecondClick    bool   `json:"hiddenAfterSecondClick"`
		ExpandedAfterSecondClick  string `json:"expandedAfterSecondClick"`
		Focused                   bool   `json:"focused"`
		HiddenAfterFocus          bool   `json:"hiddenAfterFocus"`
		ExpandedAfterFocus        string `json:"expandedAfterFocus"`
		HiddenAfterFocusThenClick bool   `json:"hiddenAfterFocusThenClick"`
		HiddenAfterBlur           bool   `json:"hiddenAfterBlur"`
		ExpandedAfterBlur         string `json:"expandedAfterBlur"`
	} `json:"why"`

	Sort struct {
		ScrollBefore float64  `json:"scrollBefore"`
		ScrollAfter  float64  `json:"scrollAfter"`
		AriaSort1    string   `json:"ariaSort1"`
		AriaSort2    string   `json:"ariaSort2"`
		Ind1         string   `json:"ind1"`
		Ind2         string   `json:"ind2"`
		IndCount     int      `json:"indCount"`
		HeadLabel    string   `json:"headLabel"`
		Changes1     []string `json:"changes1"`
		Changes2     []string `json:"changes2"`
		Keys1        []string `json:"keys1"`
		Keys2        []string `json:"keys2"`
		TotLast      bool     `json:"totLast"`
		SubParents   []string `json:"subParents"`
		BodyRows     int      `json:"bodyRows"`
	} `json:"sort"`

	DateSort struct {
		Before   []string `json:"before"`
		Asc      []string `json:"asc"`
		Desc     []string `json:"desc"`
		AscAria  string   `json:"ascAria"`
		DescAria string   `json:"descAria"`
	} `json:"dateSort"`

	Twist struct {
		Before string `json:"before"`
		After  string `json:"after"`
		Open   bool   `json:"open"`
	} `json:"twist"`

	Filter struct {
		BarCount string     `json:"barCount"`
		RowsNote string     `json:"rowsNote"`
		Visible  int        `json:"visible"`
		Subs     []subFacts `json:"subs"`
		AfterCap frameFacts `json:"afterCap"`
		Cleared  frameFacts `json:"cleared"`
	} `json:"filter"`

	Copy struct {
		ClipboardRemoved bool   `json:"clipboardRemoved"`
		Cmd              string `json:"cmd"`
		Text             string `json:"text"`
		Calls            int    `json:"calls"`
		BtnText          string `json:"btnText"`
		BtnOK            bool   `json:"btnOk"`
	} `json:"copy"`

	Scopes struct {
		AllHiddenOnLoad  bool       `json:"allHiddenOnLoad"`
		ProdHiddenOnLoad bool       `json:"prodHiddenOnLoad"`
		AllHidden        bool       `json:"allHidden"`
		ProdHidden       bool       `json:"prodHidden"`
		ProdFrame        frameFacts `json:"prodFrame"`
		SelectedTab      string     `json:"selectedTab"`
		TabIndexes       []int      `json:"tabIndexes"`
	} `json:"scopes"`

	Print struct {
		BeforeStripHidden bool   `json:"beforeStripHidden"`
		BeforeAllHidden   bool   `json:"beforeAllHidden"`
		BeforeProdHidden  bool   `json:"beforeProdHidden"`
		AfterStripHidden  bool   `json:"afterStripHidden"`
		AfterProdHidden   bool   `json:"afterProdHidden"`
		RealFired         int    `json:"realFired"`
		RealError         string `json:"realError"`
		RealState         *struct {
			StripHidden bool `json:"stripHidden"`
			AllHidden   bool `json:"allHidden"`
			ProdHidden  bool `json:"prodHidden"`
		} `json:"realState"`
	} `json:"print"`

	Exports map[string]exportFacts `json:"exports"`
}

var probeRE = regexp.MustCompile(`(?s)<pre id="PROBE">(.*?)</pre>`)

// parseProbe pulls the probe's payload out of the DOM dump. It is base64 so
// the DOM serializer's own escaping cannot corrupt it: a CSV cell carrying &
// or < would otherwise come back through --dump-dom as an entity.
func parseProbe(t *testing.T, dom string) probeResults {
	t.Helper()
	m := probeRE.FindStringSubmatch(dom)
	if m == nil {
		t.Fatalf("no <pre id=\"PROBE\"> in the DOM dump (the probe never finished)\ndump tail:\n%s", tail(dom))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(html.UnescapeString(m[1])))
	if err != nil {
		t.Fatalf("probe payload is not base64: %v", err)
	}
	var r probeResults
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("probe payload is not JSON: %v\npayload:\n%s", err, tail(string(raw)))
	}
	return r
}

// ── the test ────────────────────────────────────────────────────────────────

func TestBrowserVerification(t *testing.T) {
	if testing.Short() {
		t.Skip("browser verification drives headless Chrome; skipped under -short")
	}
	chrome, ok := findChrome()
	if !ok {
		t.Skipf("no Chrome binary found: looked for %s on PATH, then %q",
			strings.Join(chromeNames, ", "), macChromeBundle)
	}
	t.Logf("chrome: %s", chrome)

	doc := browserReport()
	var buf strings.Builder
	if err := Render(&buf, doc); err != nil {
		t.Fatalf("render the fixture: %v", err)
	}
	reportHTML := buf.String()
	if issues := StaticChecks([]byte(reportHTML)); len(issues) > 0 {
		t.Fatalf("the fixture is not a valid report: %s", strings.Join(issues, "; "))
	}

	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	probeJS, err := os.ReadFile(filepath.Join("testdata", "probe.js"))
	if err != nil {
		t.Fatalf("read testdata/probe.js: %v", err)
	}
	write("report.html", reportHTML)
	write("probe.html", probePage(t, reportHTML))
	write("stub.js", probeStub)
	write("probe.js", string(probeJS))
	write("frozen.html", freezeSecondPanel(t, reportHTML))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		// Anything under /nojs/ is served with a CSP that blocks every script:
		// the way to run the report unscripted and still be able to read the
		// result back. --blink-settings=scriptEnabled=false turns scripting off
		// for --dump-dom as well, which evaluates its expression in the page,
		// so it returns an empty document and every assertion passes vacuously.
		nojs := strings.HasPrefix(name, "nojs/")
		name = strings.TrimPrefix(name, "nojs/")
		if name == "" || strings.Contains(name, "..") {
			http.NotFound(w, r)
			return
		}
		body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// The charset is the point. Serving without one reproduces the mojibake
		// bug inside the harness: the report is U+2212, U+00B7 and U+2014
		// throughout, and Chrome falls back to windows-1252 on a bare
		// text/html.
		w.Header().Set("Content-Type", contentTypeFor(name))
		if nojs {
			w.Header().Set("Content-Security-Policy", "script-src 'none'")
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	profile := filepath.Join(t.TempDir(), "chrome-profile")

	t.Run("runtime", func(t *testing.T) {
		dom := runChrome(t, chrome, profile,
			"--virtual-time-budget=7000", "--dump-dom", srv.URL+"/probe.html")
		assertRuntime(t, parseProbe(t, dom))
	})

	t.Run("no-javascript", func(t *testing.T) {
		dom := runChrome(t, chrome, profile,
			"--virtual-time-budget=4000", "--dump-dom", srv.URL+"/nojs/report.html")
		assertNoJavaScript(t, dom)
	})

	t.Run("print", func(t *testing.T) {
		assertPrint(t, chrome, profile, srv.URL+"/report.html", t.TempDir())
	})

	t.Run("print-css-fallback", func(t *testing.T) {
		assertPrintCSSFallback(t, chrome, profile, srv.URL+"/nojs/frozen.html", t.TempDir())
	})
}

// freezeSecondPanel marks the second scope panel hidden in the markup, the way
// wireScopes marks it at runtime, so a print of the page with no script at all
// exercises the CSS half of R-11.5 on its own.
func freezeSecondPanel(t *testing.T, reportHTML string) string {
	t.Helper()
	const anchor = `<div class="scope-panel" id="panel-prod"`
	out, ok := replaceOnce(reportHTML, anchor, anchor+" hidden")
	if !ok {
		t.Fatalf("freeze: %q not found in the rendered report", anchor)
	}
	return out
}

func contentTypeFor(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	default:
		return "text/html; charset=utf-8"
	}
}

// ── assertions on the probe's results ───────────────────────────────────────

// assertRuntime checks verification.md § 4. Every failure names its assertion
// number, so a red test says which requirement broke rather than printing a
// DOM.
func assertRuntime(t *testing.T, p probeResults) {
	t.Helper()

	if p.Fatal != "" {
		t.Fatalf("the probe threw at stage %q: %s", p.Stage, p.Fatal)
	}
	if p.Stage != "done" {
		t.Fatalf("the probe stopped at stage %q without finishing", p.Stage)
	}

	// 4.1 — no uncaught exception and no console error.
	for _, e := range p.Errors {
		t.Errorf("4.1: page error: %s", e)
	}

	// The charset the harness serves. If this fails every string assertion
	// below is meaningless, so it comes first.
	if !p.Chars.Minus || !p.Chars.Middot || !p.Chars.Emdash {
		t.Fatalf("charset: the page is mojibake (U+2212 present=%v, U+00B7 present=%v, U+2014 present=%v)",
			p.Chars.Minus, p.Chars.Middot, p.Chars.Emdash)
	}

	assertCap(t, p)
	assertWhyPopover(t, p)
	assertStickyHead(t, p)
	assertRowCounts(t, p)
	assertSort(t, p)
	assertDateSort(t, p)
	assertFilter(t, p)
	assertExports(t, p)
	assertCopy(t, p)
	assertScopes(t, p)
	assertPrintListeners(t, p)
}

// assertCap covers 4.2 and 4.3: the cap is a row count bounding the viewport,
// applied only when the table is genuinely longer than it.
func assertCap(t *testing.T, p probeResults) {
	t.Helper()

	small, ok := p.Load[smallTableID]
	if !ok {
		t.Fatalf("4.2: the probe reported no frame for %q", smallTableID)
	}
	if small.MaxHeight != "" || small.TabIndex != nil || small.CapClass {
		t.Errorf("4.2 (R-6.6): a table under its cap must be left alone, got max-height=%q tabindex=%v .cap=%v",
			small.MaxHeight, deref(small.TabIndex), small.CapClass)
	}

	big, ok := p.Load[bigTableID]
	if !ok {
		t.Fatalf("4.3: the probe reported no frame for %q", bigTableID)
	}
	if big.MaxHeight == "" {
		t.Errorf("4.3 (R-6.6): a table over its cap has no max-height: %d data rows against a cap of %d",
			big.DataRows, browserCap)
	}
	if deref(big.TabIndex) != "0" {
		t.Errorf("4.3 (R-6.9): a capped scroller must be focusable, tabindex=%q", deref(big.TabIndex))
	}
	if !big.CapClass {
		t.Errorf("4.3 (R-6.6): a capped frame must carry the .cap class")
	}
	if !big.Clips {
		t.Errorf("4.3 (R-6.9): the capped scroller does not actually clip (scrollHeight == clientHeight)")
	}
	assertRowBoundary(t, "4.3 (R-6.6)", big)

	// R-6.14: the count is measured, and so is the "scroll for the rest"
	// suffix — it appears on the capped table and not on the short one.
	if want := "4 rows"; small.RowsNote != want {
		t.Errorf("4.9 (R-6.14): the short table's action strip reads %q, want %q", small.RowsNote, want)
	}
	if want := fmt.Sprintf("%d rows · scroll for the rest", bigDataRowCount()); big.RowsNote != want {
		t.Errorf("4.9 (R-6.14): the capped table's action strip reads %q, want %q", big.RowsNote, want)
	}
}

// assertRowBoundary is the "caps at a row boundary" half of 4.3: the fold
// lands on the top edge of the first hidden row, with exactly cap rows whole
// above it.
func assertRowBoundary(t *testing.T, label string, f frameFacts) {
	t.Helper()
	if f.FoldAtRow == nil {
		t.Errorf("%s: no fold measured on %q", label, f.ID)
		return
	}
	if d := *f.FoldAtRow; d > 1 || d < -1 {
		t.Errorf("%s: the fold on %q is %.2fpx from the first hidden row's top edge, not on a row boundary",
			label, f.ID, d)
	}
	if f.FullyShown == nil || *f.FullyShown != browserCap {
		t.Errorf("%s: %q shows %v whole rows above the fold, want %d",
			label, f.ID, derefInt(f.FullyShown), browserCap)
	}
}

// assertWhyPopover covers 4.23: the KPI ? opens on click and on focus, not
// only on hover, and carries no title attribute (R-10.8).
//
// It is the assertion the plan's Task 11 table dropped, and dropping it is how
// a dead control survived eleven reviews: the static gate, checkTitleOnWhyButton,
// only asks whether the button has a title, so removing the tooltip and never
// building the replacement reads green.
//
// Mutation: delete wireWhy's call from init() and the click and focus
// assertions fail; drop localPopoverCSS and the position/width/display ones do.
func assertWhyPopover(t *testing.T, p probeResults) {
	t.Helper()
	w := p.Why

	if !w.Found {
		t.Fatalf("4.23 (R-10.8): no .kpi .why button with a .pop sibling in the report")
	}
	if w.Count != 2 {
		t.Errorf("4.23 (R-10.8): %d provenance buttons, want 2 (the fixture sets Why on both KPIs)", w.Count)
	}
	if w.Title != "" {
		t.Errorf("4.23 (R-10.8): the ? carries title=%q; a title never opens on a tap", w.Title)
	}
	if w.DescribedBy == "" || w.DescribedBy != w.PopID {
		t.Errorf("4.23 (R-10.8): aria-describedby=%q does not point at the popover id %q", w.DescribedBy, w.PopID)
	}

	// The stylesheet half, measured in the browser: without the local rules a
	// .pop computes to position:static and the box is never laid out as a
	// popover at all.
	if w.PopPosition != "absolute" {
		t.Errorf("4.23 (R-10.8): .pop computes position:%s, want absolute — the popover rules are not in the document", w.PopPosition)
	}
	if w.PopWidth != "248px" {
		t.Errorf("4.23 (R-10.8): .pop computes width:%s, want 248px", w.PopWidth)
	}
	// The rule says inline-flex and the computed value is flex: .k-label is a
	// flex container, and a flex item's display is blockified. Without the
	// rule the span would compute to block, so the two states are still
	// distinguishable — which is what this is for.
	if w.WrapDisplay != "flex" && w.WrapDisplay != "inline-flex" {
		t.Errorf("4.23 (R-10.8): .whywrap computes display:%s, want flex (inline-flex, blockified as a flex item)", w.WrapDisplay)
	}

	// Closed on load, and nothing claims otherwise.
	if !w.HiddenOnLoad || w.ExpandedOnLoad != "false" {
		t.Errorf("4.23 (R-10.8): on load the popover is hidden=%v aria-expanded=%q, want true/\"false\"",
			w.HiddenOnLoad, w.ExpandedOnLoad)
	}

	// A click opens it — the path a tap takes, and the one a title attribute
	// cannot serve.
	if w.HiddenAfterClick || w.ExpandedAfterClick != "true" {
		t.Errorf("4.23 (R-10.8): after a click the popover is hidden=%v aria-expanded=%q, want false/\"true\"",
			w.HiddenAfterClick, w.ExpandedAfterClick)
	}
	if w.DisplayAfterClick == "none" {
		t.Errorf("4.23 (R-10.8): the popover computes display:none after a click, so nothing is on screen")
	}
	if w.TextAfterClick == "" {
		t.Errorf("4.23 (R-6.4): the open popover carries no provenance sentence")
	}
	if !w.HiddenAfterSecondClick || w.ExpandedAfterSecondClick != "false" {
		t.Errorf("4.23 (R-10.8): a second click left the popover hidden=%v aria-expanded=%q, want true/\"false\"",
			w.HiddenAfterSecondClick, w.ExpandedAfterSecondClick)
	}

	// Focus opens it, because a keyboard reader never clicks.
	if !w.Focused {
		t.Fatalf("4.23 (R-10.8): the probe could not focus the ?, so the focus path was never exercised")
	}
	if w.HiddenAfterFocus || w.ExpandedAfterFocus != "true" {
		t.Errorf("4.23 (R-10.8): after focus the popover is hidden=%v aria-expanded=%q, want false/\"true\"",
			w.HiddenAfterFocus, w.ExpandedAfterFocus)
	}
	// A pointer press focuses before it clicks; the click must not undo it.
	if w.HiddenAfterFocusThenClick {
		t.Errorf("4.23 (R-10.8): the click following a focus closed the popover the focus had just opened")
	}
	if !w.HiddenAfterBlur || w.ExpandedAfterBlur != "false" {
		t.Errorf("4.23 (R-10.8): after blur the popover is hidden=%v aria-expanded=%q, want true/\"false\"",
			w.HiddenAfterBlur, w.ExpandedAfterBlur)
	}
}

// assertStickyHead covers 4.4: the header is sticky and the rule under it is a
// box-shadow, not a border (a collapsed border on a sticky cell is painted by
// the row and scrolls away from under the header).
func assertStickyHead(t *testing.T, p probeResults) {
	t.Helper()
	if p.Head.Position != "sticky" {
		t.Errorf("4.4 (R-6.7): th position is %q, want sticky", p.Head.Position)
	}
	if !strings.Contains(p.Head.BoxShadow, "inset") {
		t.Errorf("4.4 (R-6.7): th rule is not an inset box-shadow: box-shadow=%q", p.Head.BoxShadow)
	}
	if p.Head.BorderBottomWidth != "0px" {
		t.Errorf("4.4 (R-6.7): th carries a border-bottom (%s) as well as its box-shadow",
			p.Head.BorderBottomWidth)
	}

	// 4.5 is one line here and covers the other half of the frame contract.
	if !p.Caption.OutsideScroller {
		t.Errorf("4.5 (R-6.8): the caption is inside the scroller and scrolls away with the rows")
	}
	if p.Caption.DescribedBy == "" || p.Caption.DescribedBy != p.Caption.CaptionID {
		t.Errorf("4.5 (R-6.8): aria-describedby=%q does not point at the caption id %q",
			p.Caption.DescribedBy, p.Caption.CaptionID)
	}
}

// assertRowCounts covers 4.21: every row the fixture carries is in the DOM.
func assertRowCounts(t *testing.T, p probeResults) {
	t.Helper()
	// A slice, not a map: a failing run has to print its tables in the same
	// order every time.
	want := []struct {
		id                   string
		body, data, sub, tot int
	}{
		{bigTableID, bigDataRowCount() + bigSubRowCount() + 1, bigDataRowCount(), bigSubRowCount(), 1},
		{smallTableID, 4, 4, 0, 0},
		{spanTableID, 5, 5, 0, 0},
		{"daily", 14, 14, 0, 0},
		{prodTableID, 16, 16, 0, 0},
	}
	for _, w := range want {
		id := w.id
		got, ok := p.Load[id]
		if !ok {
			t.Errorf("4.21 (R-7.13): no frame reported for %q", id)
			continue
		}
		if got.BodyRows != w.body || got.DataRows != w.data || got.SubRows != w.sub || got.TotRows != w.tot {
			t.Errorf("4.21 (R-7.13): %q has %d tbody rows (%d data, %d sub, %d total), want %d (%d, %d, %d)",
				id, got.BodyRows, got.DataRows, got.SubRows, got.TotRows, w.body, w.data, w.sub, w.tot)
		}
	}
}

// assertSort covers 4.6, 4.7, 4.8 and the two row kinds the sort has to
// respect: tr.tot is pinned and tr.sub travels with the row above it.
func assertSort(t *testing.T, p probeResults) {
	t.Helper()
	s := p.Sort

	// 4.6 — a capped table left mid-scroll after a sort shows an arbitrary
	// slice of the new order.
	if s.ScrollBefore <= 0 {
		t.Fatalf("4.6 (R-6.10): the probe could not scroll the frame before sorting (scrollTop=%v)", s.ScrollBefore)
	}
	if s.ScrollAfter != 0 {
		t.Errorf("4.6 (R-6.10): scrollTop is %v after a sort, want 0", s.ScrollAfter)
	}

	// 4.7 — one click sorts once. Asserting the values are ascending after the
	// first click and descending after the second catches a double binding,
	// which would sort twice per click and land back where it started.
	if s.AriaSort1 != "ascending" || s.AriaSort2 != "descending" {
		t.Errorf("4.7 (R-6.11): aria-sort went %q then %q, want ascending then descending", s.AriaSort1, s.AriaSort2)
	}
	assertOrdered(t, "4.7 (R-6.11) first click", s.Changes1, true)
	assertOrdered(t, "4.7 (R-6.11) second click", s.Changes2, false)
	if !reversed(s.Keys1, s.Keys2) {
		t.Errorf("4.7 (R-6.11): the second click did not reverse the order\n first:  %v\n second: %v", s.Keys1, s.Keys2)
	}

	// 4.8 — the indicator is appended, never a rewrite of the header's markup.
	if s.Ind1 != "▴" || s.Ind2 != "▾" {
		t.Errorf("4.8 (R-6.12): indicator glyphs were %q then %q, want ▴ then ▾", s.Ind1, s.Ind2)
	}
	if s.IndCount != 1 {
		t.Errorf("4.8 (R-6.12): %d indicator spans in the header row, want exactly 1", s.IndCount)
	}
	if s.HeadLabel != "Change" {
		t.Errorf("4.8 (R-6.12): the header label is %q after sorting, want %q — the markup was rewritten",
			s.HeadLabel, "Change")
	}

	// tr.tot is pinned last and tr.sub travels with its parent (R-6.11).
	if !s.TotLast {
		t.Errorf("4.7 (R-6.11): the tr.tot row is not last after sorting")
	}
	for _, parent := range s.SubParents {
		if parent == "" {
			t.Errorf("4.7 (R-6.11): a tr.sub row is not adjacent to a data row after sorting (parents: %v)", s.SubParents)
			break
		}
	}
	if len(s.SubParents) != bigSubRowCount() {
		t.Errorf("4.7 (R-6.11): %d tr.sub rows after sorting, want %d", len(s.SubParents), bigSubRowCount())
	}

	// 4.22 — the rows the cap hides are still in the tbody and still sorted.
	if s.BodyRows != bigDataRowCount()+bigSubRowCount()+1 {
		t.Errorf("4.22 (R-7.13): %d tbody rows after sorting, want %d",
			s.BodyRows, bigDataRowCount()+bigSubRowCount()+1)
	}

	// The disclosure row's twisty is the only other click binding on a table.
	if p.Twist.Before != "▸" || p.Twist.After != "▾" || !p.Twist.Open {
		t.Errorf("R-6.13: the disclosure twisty went %q → %q (open=%v), want ▸ → ▾ (open=true)",
			p.Twist.Before, p.Twist.After, p.Twist.Open)
	}
}

// assertDateSort is the end of the chain Fix 4 repaired: numOf returns null
// for an ISO date, so the comparator falls through to localeCompare and the
// Date column sorts chronologically (formatting.md § 7).
//
// It is asserted here rather than only in the Node tests because null is not
// the requirement — rows moving is. While numOf took parseFloat's numeric
// prefix, every date in the column parsed as 2026, Array.sort is stable, and
// the column's glyph and aria-sort flipped over rows that never moved.
//
// Mutation: restore parseFloat in numOf and Asc, Desc and Before are all the
// same list.
func assertDateSort(t *testing.T, p probeResults) {
	t.Helper()
	d := p.DateSort

	if len(d.Asc) != 14 || len(d.Desc) != 14 {
		t.Fatalf("formatting.md § 7: the probe read %d ascending and %d descending dates, want 14 of each",
			len(d.Asc), len(d.Desc))
	}
	if d.AscAria != "ascending" || d.DescAria != "descending" {
		t.Errorf("R-6.11: the Date header went aria-sort %q then %q", d.AscAria, d.DescAria)
	}
	if !sort.StringsAreSorted(d.Asc) {
		t.Errorf("formatting.md § 7: the Date column is not chronological after an ascending sort: %v", d.Asc)
	}
	if !reversed(d.Asc, d.Desc) {
		t.Errorf("formatting.md § 7: the Date column's second click did not reverse it — the comparator is a no-op\n asc:  %v\n desc: %v",
			d.Asc, d.Desc)
	}
}

// assertFilter covers 4.9, and the row cap's behaviour once a filter is
// active: applyCap measures the visible rows, not every row.
func assertFilter(t *testing.T, p probeResults) {
	t.Helper()
	f := p.Filter

	wantBar := fmt.Sprintf("%d of %d accounts", filterTermHits, bigDataRowCount())
	if f.BarCount != wantBar {
		t.Errorf("4.9 (R-6.14): the filter bar reads %q, want %q", f.BarCount, wantBar)
	}
	wantRows := fmt.Sprintf("%d of %d rows", filterTermHits, bigDataRowCount())
	if !strings.HasPrefix(f.RowsNote, wantRows) {
		t.Errorf("4.9 (R-6.14): the action strip reads %q, want it to start %q", f.RowsNote, wantRows)
	}
	if f.Visible != filterTermHits {
		t.Errorf("4.9 (R-6.14): %d rows are visible, want %d", f.Visible, filterTermHits)
	}
	if len(f.Subs) != bigSubRowCount() {
		t.Errorf("4.9 (R-6.14): %d tr.sub rows after filtering, want %d", len(f.Subs), bigSubRowCount())
	}
	hiddenSubs := 0
	for i, s := range f.Subs {
		if s.Hidden != s.ParentHidden {
			t.Errorf("4.9 (R-6.14): tr.sub %d is hidden=%v while its parent is hidden=%v — a disclosure row must travel with the row above it",
				i, s.Hidden, s.ParentHidden)
		}
		if s.Hidden {
			hiddenSubs++
		}
	}
	// The fixture puts one disclosure row under a matching parent and one
	// under a parent the filter removes, so neither branch passes vacuously.
	if hiddenSubs != 1 {
		t.Errorf("4.9 (R-6.14): %d tr.sub rows are hidden, want 1 (the fixture filters one parent out and keeps the other)", hiddenSubs)
	}

	// With 15 of 20 rows visible against a cap of 12 the table is still
	// capped, and the fold has to land on the 13th VISIBLE row. A filtered-out
	// row has no box, so measuring against every row puts the fold at a
	// negative offset and silently drops the cap.
	if f.AfterCap.Visible != filterTermHits {
		t.Errorf("4.9 (R-6.6): %d visible rows when the cap was re-measured, want %d",
			f.AfterCap.Visible, filterTermHits)
	}
	if f.AfterCap.MaxHeight == "" {
		t.Errorf("4.9 (R-6.6): the cap was dropped while a filter left %d rows visible against a cap of %d",
			f.AfterCap.Visible, browserCap)
	} else {
		assertRowBoundary(t, "4.9 (R-6.6) filtered", f.AfterCap)
	}

	// Clearing the filter restores every row and re-caps on all of them.
	if f.Cleared.Visible != bigDataRowCount() {
		t.Errorf("4.9 (R-6.14): %d rows visible after clearing the filter, want %d",
			f.Cleared.Visible, bigDataRowCount())
	}
	if f.Cleared.MaxHeight == "" {
		t.Errorf("4.9 (R-6.6): the cap was not restored after clearing the filter")
	} else {
		assertRowBoundary(t, "4.9 (R-6.6) cleared", f.Cleared)
	}
}

// assertCopy covers 4.18: with the async clipboard gone — which is every
// report opened from disk — Copy still goes through execCommand and the
// button still reports what happened.
func assertCopy(t *testing.T, p probeResults) {
	t.Helper()
	if !p.Copy.ClipboardRemoved {
		t.Fatalf("4.18 (R-7.9): the probe could not remove navigator.clipboard, so the fallback was never reached")
	}
	if p.Copy.Calls != 1 || p.Copy.Cmd != "copy" {
		t.Errorf("4.18 (R-7.9): %d execCommand call(s), last was %q, want exactly one %q",
			p.Copy.Calls, p.Copy.Cmd, "copy")
	}
	if p.Copy.BtnText != "Copied" || !p.Copy.BtnOK {
		t.Errorf("4.18 (R-7.9): the button reads %q (.ok=%v) after a successful copy, want %q (.ok=true)",
			p.Copy.BtnText, p.Copy.BtnOK, "Copied")
	}
}

// assertScopes covers the scope axis: the tab strip hides every other panel on
// load, revealing one measures its tables, and the page export follows the
// scope on screen.
func assertScopes(t *testing.T, p probeResults) {
	t.Helper()
	s := p.Scopes
	if s.AllHiddenOnLoad || !s.ProdHiddenOnLoad {
		t.Errorf("R-2.13: on load the first panel must be shown and the rest hidden, got all hidden=%v prod hidden=%v",
			s.AllHiddenOnLoad, s.ProdHiddenOnLoad)
	}
	if !s.AllHidden || s.ProdHidden {
		t.Errorf("R-2.13: after selecting the second tab, got all hidden=%v prod hidden=%v, want true/false",
			s.AllHidden, s.ProdHidden)
	}
	if s.SelectedTab != "tab-prod" {
		t.Errorf("R-10.2: aria-selected is on %q after selecting the second tab", s.SelectedTab)
	}
	if len(s.TabIndexes) != 2 || s.TabIndexes[0] != -1 || s.TabIndexes[1] != 0 {
		t.Errorf("R-10.2: the strip must hold one tab stop, tabIndex values are %v", s.TabIndexes)
	}
	// A table measures to nothing while its panel is hidden, so the cap can
	// only be applied on reveal.
	if s.ProdFrame.MaxHeight == "" {
		t.Errorf("R-6.6: the revealed panel's table was never measured: %d rows against a cap of %d and no max-height",
			s.ProdFrame.DataRows, browserCap)
	} else {
		assertRowBoundary(t, "R-6.6 revealed panel", s.ProdFrame)
	}
}

// assertPrintListeners is the script half of R-11.5. The CSS half is checked
// against a real PDF in assertPrint.
func assertPrintListeners(t *testing.T, p probeResults) {
	t.Helper()
	pr := p.Print
	if !pr.BeforeStripHidden || pr.BeforeAllHidden || pr.BeforeProdHidden {
		t.Errorf("R-11.5: on beforeprint the strip must hide and every panel show, got strip hidden=%v all hidden=%v prod hidden=%v",
			pr.BeforeStripHidden, pr.BeforeAllHidden, pr.BeforeProdHidden)
	}
	if pr.AfterStripHidden || !pr.AfterProdHidden {
		t.Errorf("R-11.5: afterprint must restore the strip and the selection, got strip hidden=%v prod hidden=%v",
			pr.AfterStripHidden, pr.AfterProdHidden)
	}
	// A real window.print(), as opposed to the synthetic events above. Task 8
	// assumed this does not fire under headless Chrome, which is why the CSS
	// fallback exists; whether it fires is a property of the engine and not of
	// this report, so it is measured rather than required. When it does fire,
	// what the report's own listener left behind is required.
	switch {
	case pr.RealFired == 0:
		t.Logf("R-11.5: a real window.print() fired no beforeprint under this Chrome (error: %q); "+
			"the CSS fallback is the only path, and print-css-fallback covers it", pr.RealError)
	case pr.RealState == nil:
		t.Errorf("R-11.5: beforeprint fired %d time(s) but the probe recorded no page state", pr.RealFired)
	case !pr.RealState.StripHidden || pr.RealState.AllHidden || pr.RealState.ProdHidden:
		t.Errorf("R-11.5: under a real window.print() the listener left strip hidden=%v all hidden=%v prod hidden=%v, want true/false/false",
			pr.RealState.StripHidden, pr.RealState.AllHidden, pr.RealState.ProdHidden)
	default:
		t.Logf("R-11.5: a real window.print() fired beforeprint and the listener revealed every scope")
	}
}

// ── assertions on the exported bytes ────────────────────────────────────────

// exportNames are the filenames R-7.11 requires, derived the way report.js
// derives them: <report>_<scope>_<YYYY-MM>_<table>, with the scope dropped
// from the source-data export because the island is the whole report.
var exportNames = []struct{ label, name string }{
	{"big-csv", browserSlug + "_all_" + browserMonth + "_" + bigTableID + ".csv"},
	{"big-csv-sorted", browserSlug + "_all_" + browserMonth + "_" + bigTableID + ".csv"},
	{"big-csv-filtered", browserSlug + "_all_" + browserMonth + "_" + bigTableID + ".csv"},
	{"span-csv", browserSlug + "_all_" + browserMonth + "_" + spanTableID + ".csv"},
	{"span-csv-filtered", browserSlug + "_all_" + browserMonth + "_" + spanTableID + ".csv"},
	{"page-csv", browserSlug + "_all_" + browserMonth + "_all-tables.csv"},
	{"page-csv-prod", browserSlug + "_prod_" + browserMonth + "_all-tables.csv"},
	{"page-json", browserSlug + "_" + browserMonth + "_source-data.json"},
}

func assertExports(t *testing.T, p probeResults) {
	t.Helper()

	for _, exp := range exportNames {
		label, want := exp.label, exp.name
		e, ok := p.Exports[label]
		switch {
		case !ok || e.Missing:
			t.Errorf("R-7.11: the %s export produced no download at all", label)
		case e.NoBlob:
			t.Errorf("R-7.11: the %s export produced no readable Blob", label)
		case e.Name != want:
			t.Errorf("R-7.11: the %s export is named %q, want %q", label, e.Name, want)
		}
	}

	assertBigCSV(t, p)
	assertSpanCSV(t, p)
	assertFilteredExports(t, p)
	assertSortedExport(t, p)
	assertBundle(t, p)
	assertJSONExport(t, p)
}

// assertBigCSV covers 4.12 and the four value rules the exporter got wrong on
// the reference implementation: 4.14, 4.15, 4.16 and 4.17, plus 4.27's
// formula guard.
func assertBigCSV(t *testing.T, p probeResults) {
	t.Helper()
	e, ok := p.Exports["big-csv"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("4.12: no bytes for the big table's CSV")
	}

	// 4.12 — the BOM is a byte assertion, read through arrayBuffer. Blob.text()
	// strips it per spec, so a BOM check through .text() always reports false.
	if len(e.Bytes) < 3 || e.Bytes[0] != 0xEF || e.Bytes[1] != 0xBB || e.Bytes[2] != 0xBF {
		t.Errorf("4.12 (R-7.6): the CSV does not begin EF BB BF, got % X", e.Bytes)
	}
	if !strings.Contains(e.Type, "csv") {
		t.Errorf("R-7.6: the CSV Blob's type is %q", e.Type)
	}

	rows := parseCSV(t, "big-csv", e.Text)
	wantRows := 1 + bigDataRowCount() + 1 // header, data, pinned total
	if len(rows) != wantRows {
		t.Fatalf("4.22 (R-7.13): the CSV has %d records, want %d (header + %d rows + total)",
			len(rows), wantRows, bigDataRowCount())
	}
	for i, r := range rows {
		if len(r) != 5 {
			t.Errorf("R-7.4: CSV record %d has %d fields, want 5: %q", i, len(r), r)
		}
	}
	if got := strings.Join(rows[0], ","); got != "Account,Amount,Share,Trend,Change" {
		t.Errorf("R-7.1: the CSV header is %q", got)
	}

	// 4.14 — a negative cell exports as a signed ASCII number, with the unit
	// and the U+2212 gone.
	if r := csvRow(rows, negativeAccount); r == nil {
		t.Errorf("4.14 (R-7.7): no CSV row for %q", negativeAccount)
	} else {
		if r[4] != "-2.7" {
			t.Errorf("4.14 (R-7.7): the negative change exported as %q, want %q (the cell reads %q)",
				r[4], "-2.7", sfmt.Pct(-2.7, 1))
		}
		if r[1] != "-1204" {
			t.Errorf("4.14 (R-7.7): the negative amount exported as %q, want %q (the cell reads %q)",
				r[1], "-1204", sfmt.Amount(-1204))
		}
	}

	// 4.15 — a placeholder dash in a numeric column is no value.
	if r := csvRow(rows, absentAccount); r == nil {
		t.Errorf("4.15 (R-7.7): no CSV row for %q", absentAccount)
	} else if r[1] != "" || r[2] != "" {
		t.Errorf("4.15 (R-7.7): the placeholder %q exported as amount=%q share=%q, want empty",
			sfmt.Absent, r[1], r[2])
	}

	// 4.16 — the rank badge is a decoration on the key, not part of it.
	if r := csvRow(rows, rankedAccount); r == nil {
		t.Errorf("4.16 (R-7.8): the rank badge leaked into the exported name; rows: %v", csvKeys(rows))
	}

	// 4.17 — a bar-only cell has no text; its value lives in data-x. It exports
	// as "1" rather than the literal data-x "1.0" because BarOnlyCell carries
	// class="n" (modules.md § Cell kinds), so the value goes through the
	// numeric conversion like any other numeric cell (R-7.7). Drop the class
	// from the constructor and this reads "1.0" again.
	if r := csvRow(rows, browserBigRows[0].name); r == nil {
		t.Errorf("4.17 (R-7.8): no CSV row for %q", browserBigRows[0].name)
	} else if r[3] != "1" {
		t.Errorf("4.17 (R-7.8): the bar-only cell exported as %q, want %q", r[3], "1")
	}

	// 4.27 — a cell that stayed text and begins with = is a formula to a
	// spreadsheet.
	if r := csvRow(rows, "'"+formulaAccount); r == nil {
		t.Errorf("4.27 (R-7.14): %q was not exported as %q; rows: %v",
			formulaAccount, "'"+formulaAccount, csvKeys(rows))
	}

	// The disclosure button and the sub-rows it reveals are not data.
	if r := csvRow(rows, "acct-03-ops"); r == nil {
		t.Errorf("R-7.8: the disclosure button leaked into the exported key; rows: %v", csvKeys(rows))
	}
	if strings.Contains(e.Text, "sub-detail-") {
		t.Errorf("R-7.1a: a tr.sub row was exported as data")
	}

	// 4.28 — Copy and CSV of the same table agree, tabs vs commas aside.
	assertCopyMatchesCSV(t, p.Copy.Text, rows)
}

// assertCopyMatchesCSV is 4.28. The clipboard payload is the same grid as the
// CSV, so the only legitimate differences are the separator, the line ending
// and the BOM.
func assertCopyMatchesCSV(t *testing.T, tsv string, csvRows [][]string) {
	t.Helper()
	if tsv == "" {
		t.Fatalf("4.28 (R-7.1b): the clipboard payload is empty")
	}
	lines := strings.Split(strings.TrimRight(tsv, "\n"), "\n")
	if len(lines) != len(csvRows) {
		t.Fatalf("4.28 (R-7.1b): Copy produced %d rows, CSV produced %d", len(lines), len(csvRows))
	}
	for i, line := range lines {
		got := strings.Split(line, "\t")
		want := csvRows[i]
		if len(got) != len(want) {
			t.Errorf("4.28 (R-7.1b): row %d is %d wide in Copy and %d wide in CSV", i, len(got), len(want))
			continue
		}
		for j := range got {
			if got[j] != want[j] {
				t.Errorf("4.28 (R-7.1b): row %d field %d is %q in Copy and %q in CSV", i, j, got[j], want[j])
			}
		}
	}
}

// assertSpanCSV covers 4.10: a spanned body is walked as a grid, so every row
// is the same width and every value is under its own header.
func assertSpanCSV(t *testing.T, p probeResults) {
	t.Helper()
	e, ok := p.Exports["span-csv"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("4.10: no bytes for the spanned table's CSV")
	}
	want := [][]string{
		{"Plan", "Account", "Commitment", "Utilisation"},
		{"sp-alpha", "acct-a", "1000", "91"},
		{"sp-alpha", "acct-b", "2000", "82"},
		{"sp-alpha", "acct-c", "3000", "73"},
		{"sp-beta", "acct-d", "4000", "64"},
		{"sp-beta", "acct-e", "5000", "55"},
	}
	assertGrid(t, "4.10 (R-7.4)", parseCSV(t, "span-csv", e.Text), want)
}

// assertFilteredExports covers 4.11: an export is the rows as they stand, and
// a hidden row still carries its spans forward to the rows below it.
func assertFilteredExports(t *testing.T, p probeResults) {
	t.Helper()

	if e, ok := p.Exports["span-csv-filtered"]; ok && !e.Missing && !e.NoBlob {
		want := [][]string{
			{"Plan", "Account", "Commitment", "Utilisation"},
			{"sp-alpha", "acct-b", "2000", "82"},
		}
		assertGrid(t, "4.11 (R-7.5) filtered to "+spanFilterTerm,
			parseCSV(t, "span-csv-filtered", e.Text), want)
	} else {
		t.Errorf("4.11 (R-7.5): no bytes for the filtered spanned table's CSV")
	}

	e, ok := p.Exports["big-csv-filtered"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("4.11 (R-7.5): no bytes for the filtered big table's CSV")
	}
	rows := parseCSV(t, "big-csv-filtered", e.Text)
	wantRows := 1 + filterTermHits + 1 // header, matches, pinned total
	if len(rows) != wantRows {
		t.Errorf("4.11 (R-7.5): the filtered CSV has %d records, want %d", len(rows), wantRows)
	}
	for _, name := range []string{formulaAccount, absentAccount, rankedAccount, markerAll, "bar-only-row"} {
		if strings.Contains(e.Text, name) {
			t.Errorf("4.11 (R-7.5): %q does not match %q but is in the filtered export", name, filterTerm)
		}
	}
}

// assertSortedExport is 4.22's second half: the rows the cap hides are
// exported, and in the order the sort left them.
func assertSortedExport(t *testing.T, p probeResults) {
	t.Helper()
	e, ok := p.Exports["big-csv-sorted"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("4.22: no bytes for the sorted big table's CSV")
	}
	rows := parseCSV(t, "big-csv-sorted", e.Text)
	if len(rows) != 1+bigDataRowCount()+1 {
		t.Fatalf("4.22 (R-7.13): the sorted CSV has %d records, want %d",
			len(rows), 1+bigDataRowCount()+1)
	}
	got := make([]string, 0, bigDataRowCount())
	for _, r := range rows[1 : len(rows)-1] {
		got = append(got, strings.TrimPrefix(r[0], "'"))
	}
	if strings.Join(got, "|") != strings.Join(p.Sort.Keys2, "|") {
		t.Errorf("4.22 (R-6.6): the export order does not match the DOM order after sorting\n DOM:    %v\n export: %v",
			p.Sort.Keys2, got)
	}
}

// assertBundle covers R-7.12: the all-tables CSV opens with a provenance block
// naming the report, the scope, the month, the metric and the generated-at
// time, before the first table.
func assertBundle(t *testing.T, p probeResults) {
	t.Helper()
	e, ok := p.Exports["page-csv"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("R-7.12: no bytes for the all-tables bundle")
	}
	if len(e.Bytes) < 3 || e.Bytes[0] != 0xEF || e.Bytes[1] != 0xBB || e.Bytes[2] != 0xBF {
		t.Errorf("4.12 (R-7.6): the bundle does not begin EF BB BF, got % X", e.Bytes)
	}

	rows := parseCSV(t, "page-csv", e.Text)
	want := [][]string{
		{"Report", "Costs Report"},
		{"Scope", browserScopeAll},
		{"Reporting month", browserMonth},
		{"Metric", "Net amortized cost"},
		{"Generated", "2026-07-02 00:00:00 UTC"},
		{"Window", "2026-07-01 – 2026-07-31"},
	}
	if len(rows) < len(want) {
		t.Fatalf("R-7.12: the bundle has %d records, too few for a provenance block", len(rows))
	}
	assertGrid(t, "R-7.12", rows[:len(want)], want)

	// The block comes before the first table, and a table announces itself
	// with a single-field label record.
	first := -1
	for i, r := range rows {
		if len(r) == 1 {
			first = i
			break
		}
	}
	if first != len(want) {
		t.Errorf("R-7.12: the first table label is record %d, want %d — the provenance block is not first",
			first, len(want))
	}
	if !strings.Contains(e.Text, markerAll) {
		t.Errorf("R-7.12: the bundle for the %q scope does not carry %q", browserScopeAll, markerAll)
	}
	if strings.Contains(e.Text, markerProd) {
		t.Errorf("R-7.12: the bundle for the %q scope carries a row from another scope", browserScopeAll)
	}

	// The same bundle taken with the second scope on screen follows it.
	prod, ok := p.Exports["page-csv-prod"]
	if !ok || prod.Missing || prod.NoBlob {
		t.Fatalf("R-7.12: no bytes for the second scope's bundle")
	}
	prodRows := parseCSV(t, "page-csv-prod", prod.Text)
	if len(prodRows) < 2 || prodRows[1][0] != "Scope" || prodRows[1][1] != browserScopePrd {
		t.Errorf("R-7.12: the second scope's bundle names the scope as %v, want %q", prodRows[1], browserScopePrd)
	}
	if !strings.Contains(prod.Text, markerProd) || strings.Contains(prod.Text, markerAll) {
		t.Errorf("R-7.12: the second scope's bundle carries the wrong panel's rows")
	}
}

// assertJSONExport covers 4.12's second half and 4.13.
func assertJSONExport(t *testing.T, p probeResults) {
	t.Helper()
	e, ok := p.Exports["page-json"]
	if !ok || e.Missing || e.NoBlob {
		t.Fatalf("4.13: no bytes for the source-data export")
	}
	if len(e.Bytes) >= 3 && e.Bytes[0] == 0xEF && e.Bytes[1] == 0xBB && e.Bytes[2] == 0xBF {
		t.Errorf("4.12 (R-7.6): the JSON export begins with a BOM, which breaks a strict parser")
	}
	if !json.Valid([]byte(e.Text)) {
		t.Errorf("4.13 (R-7.6): the JSON export does not parse: %s", tail(e.Text))
	}
	if !strings.Contains(e.Type, "json") {
		t.Errorf("R-7.6: the JSON Blob's type is %q", e.Type)
	}
}

// ── small helpers ───────────────────────────────────────────────────────────

func parseCSV(t *testing.T, label, text string) [][]string {
	t.Helper()
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatalf("the %s export is not CSV: %v", label, err)
	}
	return rows
}

// csvRow finds the record whose first field is key.
func csvRow(rows [][]string, key string) []string {
	for _, r := range rows {
		if len(r) > 0 && r[0] == key {
			return r
		}
	}
	return nil
}

func csvKeys(rows [][]string) []string {
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) > 0 {
			keys = append(keys, r[0])
		}
	}
	return keys
}

func assertGrid(t *testing.T, label string, got, want [][]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d records, want %d\n got:  %v\n want: %v", label, len(got), len(want), got, want)
		return
	}
	for i := range want {
		if len(got[i]) != len(want[i]) {
			t.Errorf("%s: record %d is %d wide, want %d: %q", label, i, len(got[i]), len(want[i]), got[i])
			continue
		}
		for j := range want[i] {
			if got[i][j] != want[i][j] {
				t.Errorf("%s: record %d field %d is %q, want %q", label, i, j, got[i][j], want[i][j])
			}
		}
	}
}

// assertOrdered checks a column of formatted figures is monotonic. The values
// arrive as they read on screen — "1.2%", "−2.7%" — and are parsed the way
// report.js parses them.
func assertOrdered(t *testing.T, label string, cells []string, ascending bool) {
	t.Helper()
	if len(cells) < 2 {
		t.Errorf("%s: only %d values to compare", label, len(cells))
		return
	}
	prev, ok := parseScreenNumber(cells[0])
	if !ok {
		t.Errorf("%s: %q is not a number", label, cells[0])
		return
	}
	for _, c := range cells[1:] {
		v, ok := parseScreenNumber(c)
		if !ok {
			t.Errorf("%s: %q is not a number", label, c)
			return
		}
		if ascending && v < prev {
			t.Errorf("%s: not ascending: %v then %v in %v", label, prev, v, cells)
			return
		}
		if !ascending && v > prev {
			t.Errorf("%s: not descending: %v then %v in %v", label, prev, v, cells)
			return
		}
		prev = v
	}
}

var screenNoise = strings.NewReplacer("−", "-", "$", "", ",", "", "%", "", "▴", "", "▾", "", " ", "")

func parseScreenNumber(s string) (float64, bool) {
	v, err := strconv.ParseFloat(screenNoise.Replace(s), 64)
	return v, err == nil
}

func reversed(a, b []string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if a[i] != b[len(b)-1-i] {
			return false
		}
	}
	return true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt(n *int) int {
	if n == nil {
		return -1
	}
	return *n
}

// ── 4.20: the report with JavaScript off ────────────────────────────────────

var (
	bandRE       = regexp.MustCompile(`<section class="band"`)
	rowRE        = regexp.MustCompile(`<tr\b`)
	svgRE        = regexp.MustCompile(`<svg\b`)
	scopePanelRE = regexp.MustCompile(`<div class="scope-panel"[^>]*>`)
	scopeHeadRE  = regexp.MustCompile(`<h2 class="scopehead">([^<]*)</h2>`)
)

// assertNoJavaScript covers 4.20 and 4.20a: the script enhances markup Go
// already emitted, so turning it off leaves a report that is longer, unsorted
// and complete, with every scope stacked under its own heading.
func assertNoJavaScript(t *testing.T, dom string) {
	t.Helper()

	// Five sections under the first scope, one under the second.
	if got, want := len(bandRE.FindAllString(dom, -1)), 6; got != want {
		t.Errorf("4.20 (R-2.12): %d sections with JavaScript off, want %d", got, want)
	}

	// Every body row of every table, plus one header row each.
	wantRows := (bigDataRowCount() + bigSubRowCount() + 1) + 4 + 5 + 14 + 16 + 5
	if got := len(rowRE.FindAllString(dom, -1)); got != wantRows {
		t.Errorf("4.20 (R-2.12): %d <tr> with JavaScript off, want %d", got, wantRows)
	}

	if got := len(svgRE.FindAllString(dom, -1)); got < 1 {
		t.Errorf("4.20 (R-2.12): no figure survives with JavaScript off")
	}

	// Every row is reachable: nothing is truncated, capped or hidden.
	for _, r := range browserBigRows {
		if !strings.Contains(dom, html.EscapeString(r.name)) {
			t.Errorf("4.20 (R-7.13): row %q is missing with JavaScript off", r.name)
		}
	}

	// 4.20a — every scope renders, stacked, each under its own heading.
	panels := scopePanelRE.FindAllString(dom, -1)
	if len(panels) != 2 {
		t.Errorf("4.20a (R-2.13): %d scope panels with JavaScript off, want 2", len(panels))
	}
	for _, p := range panels {
		if strings.Contains(p, "hidden") {
			t.Errorf("4.20a (R-2.13): a scope panel is hidden with JavaScript off: %s", p)
		}
	}
	heads := scopeHeadRE.FindAllStringSubmatch(dom, -1)
	got := make([]string, 0, len(heads))
	for _, h := range heads {
		got = append(got, html.UnescapeString(h[1]))
	}
	if strings.Join(got, "|") != browserScopeAll+"|"+browserScopePrd {
		t.Errorf("4.20a (R-2.13): scope headings are %v, want [%q %q]", got, browserScopeAll, browserScopePrd)
	}
	if !strings.Contains(dom, markerProd) {
		t.Errorf("4.20a (R-2.13): the second scope's rows are missing with JavaScript off")
	}
}

// ── § 6: the PDF ────────────────────────────────────────────────────────────

var wsRE = regexp.MustCompile(`\s+`)

// assertPrint is the other half of R-11.5. beforeprint and afterprint do not
// fire under Chrome's Page.printToPDF, which is how verification.md § 6 makes
// a PDF, so the script's reveal cannot carry the requirement on its own: the
// @media print block appended in InlineCSS has to. This proves it against a
// real PDF rather than against the stylesheet text.
func assertPrint(t *testing.T, chrome, profile, url, outDir string) {
	t.Helper()
	text := pdfText(t, chrome, profile, url, outDir)

	// R-11.1 — every row of every capped table is in the PDF. The big table
	// caps at 12 of 20 on screen.
	for _, r := range browserBigRows {
		if !strings.Contains(text, r.name) {
			t.Errorf("R-11.1: row %q of a capped table is missing from the PDF", r.name)
		}
	}

	// R-11.5 — every scope, each under its heading, and no tab strip. The
	// strip and the heading carry the same label, so one occurrence of each
	// label says both things at once.
	for _, label := range []string{browserScopeAll, browserScopePrd} {
		if n := strings.Count(text, label); n != 1 {
			t.Errorf("R-11.5: the scope label %q appears %d times in the PDF, want exactly 1 (its heading, with the tab strip gone)",
				label, n)
		}
	}
	if !strings.Contains(text, markerProd) {
		t.Errorf("R-11.5: the second scope's rows are missing from the PDF")
	}

	// R-11.3 — no export control on paper.
	for _, control := range []string{"All tables", "Source data", "Copy"} {
		if strings.Contains(text, control) {
			t.Errorf("R-11.3: the %q control is printed in the PDF", control)
		}
	}
}

// assertPrintCSSFallback isolates the CSS half of R-11.5.
//
// The page is served with a CSP that blocks every script and with the second
// panel already carrying the hidden attribute wireScopes would have set, so
// neither the beforeprint listener nor anything else in report.js can be the
// thing that reveals it. What is left is the @media print block InlineCSS
// appends: .scope-panel[hidden] { display: block !important } and
// .scopes { display: none !important }.
//
// It matters because the listener cannot be relied on everywhere: afterprint
// never fires on some engines, which would leave the strip hidden for good,
// and the artefact R-11.5 exists to prevent is a PDF carrying one scope of
// four.
func assertPrintCSSFallback(t *testing.T, chrome, profile, url, outDir string) {
	t.Helper()
	text := pdfText(t, chrome, profile, url, outDir)

	if !strings.Contains(text, markerProd) {
		t.Errorf("R-11.5: with no script running, the hidden scope's rows are missing from the PDF — the @media print override did not fire")
	}
	for _, label := range []string{browserScopeAll, browserScopePrd} {
		if n := strings.Count(text, label); n != 1 {
			t.Errorf("R-11.5: the scope label %q appears %d times in the unscripted PDF, want exactly 1", label, n)
		}
	}
}

// pdfText prints the page at url and returns its text layer with whitespace
// collapsed, so a heading broken across two lines still matches.
func pdfText(t *testing.T, chrome, profile, url, outDir string) string {
	t.Helper()
	pdf := filepath.Join(outDir, "out.pdf")
	runChrome(t, chrome, profile,
		"--print-to-pdf="+pdf, "--no-pdf-header-footer",
		"--virtual-time-budget=7000", url)

	fi, err := os.Stat(pdf)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("§ 6: no PDF was produced: %v", err)
	}
	tool, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skipf("§ 6: pdftotext is not installed, so the PDF's text layer cannot be read (the PDF itself rendered, %d bytes)", fi.Size())
	}
	out, err := exec.Command(tool, pdf, "-").Output() //nolint:gosec // tool is resolved by LookPath
	if err != nil {
		t.Fatalf("§ 6: pdftotext: %v", err)
	}
	return wsRE.ReplaceAllString(string(out), " ")
}
