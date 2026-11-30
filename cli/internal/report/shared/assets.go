package shared

import (
	"embed"
	"encoding/base64"
	"html/template"
	"strconv"
	"strings"
	"sync"
)

// The files are named one by one rather than matched by assets/*: a glob
// would embed assets/report.test.js into every shipped binary, and nothing in
// the binary needs it. The Node test runs against the file on disk.
//
//go:embed assets/tokens.css assets/report.css assets/report.js assets/fonts/*.woff2
var assetFS embed.FS

var (
	inlineCSS     template.CSS
	inlineCSSOnce sync.Once

	inlineJS     template.JS
	inlineJSOnce sync.Once
)

// localPrintCSS is appended after the vendored stylesheets. It is the only
// CSS this package writes, and it exists because the script cannot carry
// R-11.5 alone.
//
// wireScopes hides inactive panels with the hidden attribute and reveals them
// again on beforeprint. That covers a reader pressing Ctrl-P. It does not
// cover Chrome's Page.printToPDF — the path verification.md § 6 uses to make
// a PDF — because neither beforeprint nor afterprint fires there, and on some
// engines afterprint never fires at all, which would leave the tab strip
// hidden for good. Either way the artefact R-11.5 exists to prevent is a PDF
// carrying one scope of four.
//
// hidden is a UA stylesheet rule rather than an inline style, so a stylesheet
// can override it and this works. It belongs upstream in report.css's @media
// print block, which has no scope rules today; until it lands there, it lives
// here where the vendored copies stay byte-identical to their source.
const localPrintCSS = `

/* Local addition, pending upstream. R-11.5: a PDF carries every scope.
   beforeprint/afterprint do not fire under Chrome's Page.printToPDF, so the
   script's reveal cannot be relied on for a headless PDF. ` + "`hidden`" + ` is a UA
   rule, not an inline style, so a stylesheet can override it. */
@media print {
  .scope-panel[hidden] { display: block !important; }
  .scopes { display: none !important; }
}
`

// localPopoverCSS is the second local addition, appended for the same reason
// as localPrintCSS and under the same rule.
//
// modules.md § KPI row specifies four rules for the provenance popover —
// .whywrap, .pop, .pop[hidden] and the hover/focus-within reveal — and the
// vendored report.css carries none of them. It styles .why alone, because the
// reference mockup still used a native title attribute and never needed a
// popover box; the vendored copy is behind its own spec, and REQUIREMENTS.md
// § 12.3 names that title as the defect to fix.
//
// Without these rules the markup section_kpis.html emits is a dead control:
// hidden is a UA stylesheet rule, nothing in the document removes it, and the
// ? renders, takes focus, reports aria-expanded="false" and does nothing on
// hover, focus or click. R-10.8 is a MUST.
//
// This is the hover and focus half. wireWhy in report.js is the click and
// keyboard half, because CSS cannot latch a popover open for a tap — which is
// the whole reason a title attribute is forbidden. Both are needed; neither is
// sufficient. It belongs upstream in report.css beside .why, and until it
// lands there it lives here where the vendored copies stay byte-identical to
// their source.
const localPopoverCSS = `

/* Local addition, pending upstream. R-10.8: the KPI provenance ? opens on
   hover, on focus and on click. report.css styles .why but defines neither
   .whywrap nor .pop, so the popover its own specified markup carries has no
   box and never shows. Transcribed from modules.md § KPI row. */
.whywrap { position: relative; display: inline-flex; }
.pop { position: absolute; left: -8px; top: calc(100% + 7px); z-index: 5; width: 248px; }
.pop[hidden] { display: none; }
/* a pointer gets the quick read; a tap gets the same sentence, from wireWhy */
.whywrap:hover .pop, .whywrap:focus-within .pop { display: block !important; }
`

// InlineCSS returns the complete stylesheet for embedding in <style> elements.
// The result is computed once and cached: @font-face declarations with
// base64-encoded WOFF2 data URIs, followed by tokens.css, followed by
// report.css.
func InlineCSS() template.CSS {
	inlineCSSOnce.Do(func() {
		var sb strings.Builder

		// Font definitions: family, weight, and filename.
		fonts := []struct {
			family string
			weight int
			file   string
		}{
			{"IBM Plex Sans", 400, "assets/fonts/IBMPlexSans-Regular-Latin1.woff2"},
			{"IBM Plex Sans", 600, "assets/fonts/IBMPlexSans-SemiBold-Latin1.woff2"},
			{"IBM Plex Mono", 400, "assets/fonts/IBMPlexMono-Regular-Latin1.woff2"},
			{"IBM Plex Mono", 600, "assets/fonts/IBMPlexMono-SemiBold-Latin1.woff2"},
		}

		// Generate @font-face declarations.
		for _, font := range fonts {
			data, err := assetFS.ReadFile(font.file)
			if err != nil {
				panic("failed to read embedded font: " + err.Error())
			}
			encoded := base64.StdEncoding.EncodeToString(data)

			sb.WriteString("@font-face {\n")
			sb.WriteString("  font-family: \"")
			sb.WriteString(font.family)
			sb.WriteString("\";\n")
			sb.WriteString("  font-weight: ")
			sb.WriteString(strconv.Itoa(font.weight))
			sb.WriteString(";\n")
			sb.WriteString("  font-style: normal;\n")
			sb.WriteString("  src: url(data:font/woff2;base64,")
			sb.WriteString(encoded)
			sb.WriteString(") format(\"woff2\");\n")
			sb.WriteString("}\n\n")
		}

		// Append tokens.css.
		tokensCSS, err := assetFS.ReadFile("assets/tokens.css")
		if err != nil {
			panic("failed to read tokens.css: " + err.Error())
		}
		sb.Write(tokensCSS)
		sb.WriteString("\n")

		// Append report.css.
		reportCSS, err := assetFS.ReadFile("assets/report.css")
		if err != nil {
			panic("failed to read report.css: " + err.Error())
		}
		sb.Write(reportCSS)

		// Local additions go last, after the vendored files and never inside
		// them: report.css and tokens.css are copied byte for byte and pinned
		// by digest, so anything this package needs on top is appended here
		// where the diff is visible and the pin still holds.
		sb.WriteString(localPrintCSS)
		sb.WriteString(localPopoverCSS)

		inlineCSS = template.CSS(sb.String())
	})

	return inlineCSS
}

// InlineJS returns the behaviour layer for embedding in the single <script>
// element (R-3.1). The result is computed once and cached.
//
// The script enhances markup that is already complete: it sorts, filters,
// caps, switches scope panels and exports, and it renders nothing (R-2.11,
// R-2.12). A report served with JavaScript disabled loses the tabs and the
// controls and keeps every section, row and figure.
func InlineJS() template.JS {
	inlineJSOnce.Do(func() {
		js, err := assetFS.ReadFile("assets/report.js")
		if err != nil {
			panic("failed to read report.js: " + err.Error())
		}
		inlineJS = template.JS(js) //nolint:gosec // a vendored asset, not user input
	})

	return inlineJS
}
