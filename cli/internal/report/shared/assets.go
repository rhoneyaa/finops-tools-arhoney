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
