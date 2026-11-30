// Package shared is the render layer every HTML report is built on: one
// shell, one stylesheet, one behaviour layer, and a small set of section
// modules that every report composes rather than re-implements.
//
// The normative specification lives in the finops-report-format repository
// (REQUIREMENTS.md, modules.md, formatting.md). This comment says how to use
// the package; it does not restate the spec, and where the two disagree the
// spec wins. Requirement ids (R-1.2, R-6.6, …) refer to REQUIREMENTS.md.
//
// # The generate / render split
//
// A report is two functions. The first is pure: it takes the struct core/
// assembled and returns a [Report], formatting every figure into a string on
// the way (R-1.2). The second does nothing but hand that value to [Render].
//
//	func costsReport(r corereport.CostsReport) (shared.Report, error) // pure
//	func RenderCostsHTML(w io.Writer, r corereport.CostsReport) error // io
//
// The split is what makes a report testable without parsing HTML (R-6.3): the
// section list, the KPI polarities and the totals are assertions on a struct.
// It is also where a report refuses: costsReport returns an error for a
// currency the formatters cannot express, and [Render] validates before it
// writes a byte, so a rejected report writes nothing at all.
//
// # Sections and panels
//
// A [Section] is one band: an id, a heading, an optional note and lede, the
// name of a partial, and a typed view model for it. A [Panel] is one scope's
// worth of sections. A report with no scope axis emits exactly one Panel with
// Scope{ID: "all"}, and the shell then omits the tab strip (R-2.8). Sections
// that do not vary by scope go in Report.Shared and render once (R-2.9).
//
// Every panel is in the document at once (R-2.13), so section anchors are
// namespaced per scope when there is more than one. Table ids are not: a
// multi-scope report emitting one Table under two panels produces two
// elements with one id, and [StaticChecks] fails on it.
//
// Five fields are the provenance block R-7.12 requires at the head of the CSV
// bundle: Title, Slug, Month, Metric and GeneratedAt (the scope comes from the
// panel). [Validate] requires all five, the shell publishes them in the
// masthead and as data attributes, and report.js reads the attributes — the
// requirement does not depend on a report author remembering a MetaPair.
//
// # The partials and their view models
//
//	Partial           View model   Use for
//	"section_kpis"    KPIRow       a row of metric cards (R-6.1)
//	"section_table"   Table        every table on every report (R-6.5)
//	"section_figure"  Figure       a chart and the table carrying its numbers
//	""                nil          a heading and lede with no body
//
// A [Figure] must carry a Table (R-6.17); a nil Chart renders the table alone,
// which is also the no-data path. [Table.RowCap] bounds the viewport and never
// the data: every row is in the document, the sort, the filter and the export
// (R-6.6, R-7.13).
//
// Cells are built with the constructors in table.go ([Key], [KeyGloss], [Num],
// [Quiet], [Chip]) and the drawing helpers in figure.go ([ShareBarCell],
// [BarOnlyCell], [SparklineCell]). Nothing in this package formats a number:
// figures arrive as strings from the format subpackage.
//
// # Adding a report
//
//  1. Write the pure function. Build the sections in document order, format
//     every figure through shared/format, and sort anything ranged over so two
//     runs are byte-identical (R-3.6).
//  2. Derive a quantity shown twice from one variable, formatted once. A total
//     KPI and a table's total row that are computed separately will eventually
//     disagree, which is the failure R-8.4 exists to prevent.
//  3. Write the footnotes: metric basis, window, generated-at in UTC, every
//     exclusion that moves a figure (R-8.7).
//  4. Set SourceJSON to the core struct marshalled once, at full precision,
//     with no truncation (R-7.2, R-7.3).
//  5. Test the struct, then render and assert [StaticChecks] is clean and that
//     two renders of one fixture are byte-identical.
//
// # A new module is an upstream change first
//
// If a report needs a cell kind, a chart type or a section the modules above
// do not have, the change belongs in finops-report-format before it belongs
// here (R-1.3, R-9.1). A module invented inside one report is a module the
// other reports cannot use and nobody specified.
//
// # Where this layer departs from the spec, and why
//
// Every departure is local, deliberate and owed upstream. This is the index;
// the reasoning lives in a comment at each site, and nothing here is a licence
// to add a ninth. The rule stays R-1.3: the spec wins, and a disagreement is
// raised there rather than absorbed here.
//
// Shape of the modules, decided while converting the costs report:
//
//   - The OU table renders hierarchy as a Parent column. An indented tree cell
//     is not a kind this package has; inventing one in a report is exactly the
//     growth R-9.1 forbids. A tree cell kind should be raised upstream.
//   - The formatters emit "$" unconditionally (formatting.md § 4), so a report
//     in another currency is refused with the currency named rather than
//     printed with the wrong symbol. A currency-aware formatter is an upstream
//     change.
//
// Code the spec gets wrong, corrected here rather than transcribed. The spec's
// requirements bind; its reference snippets do not:
//
//   - format.Compact departs from formatting.md § 4's K and default cases,
//     which pass a signed value to group() and render −412 as "-,412".
//   - applyCap adds a !r.hidden term to modules.md's row filter. A
//     filtered-out row has no box, so measuring one puts the fold at a
//     negative offset and silently drops the cap (R-6.6).
//   - numOf requires the WHOLE string to parse, where formatting.md § 7's
//     snippet takes parseFloat's numeric prefix. The prefix rule makes every
//     date in a column parse as its year — one value for every row, so a Date
//     column's sort moves nothing — and makes a ranked key sort as its badge.
//     Returning null puts both on § 7's own localeCompare fallback.
//
// Gaps the spec has not filled, held locally until it does:
//
//   - format.Amount and format.AmountCompact. formatting.md § 2 has no
//     magnitude-with-a-minus formatter, and a cost line carrying a refund or a
//     Savings Plans negation needs one: USD prints −$1,204 as $1,204 and SUSD
//     writes "+$1,204" on an ordinary amount.
//   - localPrintCSS in assets.go. R-11.5 wants every scope in a PDF;
//     beforeprint does not fire under Chrome's Page.printToPDF, so the
//     stylesheet has to reveal hidden panels and report.css's @media print
//     block has no scope rules.
//   - localPopoverCSS in assets.go. modules.md § KPI row specifies .whywrap,
//     .pop, .pop[hidden] and the hover/focus-within reveal; report.css styles
//     .why alone, because the reference mockup still used the title attribute
//     R-10.8 forbids. Without them the provenance ? is a dead control.
//
// Verification:
//
//   - [StaticChecks] implements verification.md § 3 in Go rather than as the
//     shell pipeline the spec writes, so every render test runs it and a
//     violation fails the commit that introduces it. Its checkRawColour is
//     also narrower than § 3's: it reads style attributes and SVG presentation
//     attributes rather than all stripped markup (commit 099974c).
package shared
