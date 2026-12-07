package shared

import (
	"errors"
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
)

// Figure is the view model for the section_figure partial (R-2.6).
type Figure struct {
	Title string
	Cap   string
	// Chart is the line chart to render. A nil Chart, or one whose series have
	// no points, renders the table alone — the no-data path. The figure's view
	// model calls LineChartSVG itself, which is what makes ValidateLineChart
	// reachable from Validate(Report): it can walk each Figure, see its Chart,
	// and enforce R-4.7 (no fourth categorical slot).
	Chart  *LineChart
	Legend []LegendItem
	// Table carries the same numbers as the chart and is REQUIRED: every chart
	// must be accompanied by one (R-6.17). Validate rejects a nil Table.
	Table *Table
}

// LegendItem is one entry in a chart legend.
type LegendItem struct {
	Label string
	Color string // a token reference, e.g. "var(--series-1)"
}

// SwatchStyle is the legend swatch's inline style.
//
// It is a method returning template.CSS rather than a value the template
// interpolates, because html/template's CSS escaper rejects var(--series-1)
// outright: style="background:{{.Color}}" renders background:ZgotmplZ and the
// swatch loses its colour with nothing in the output to say why. A legend with
// colourless swatches fails R-4.16 and R-10.7, and only on a chart with two or
// more series, which is a shape the converted report does not have.
//
// Nothing is validated here on purpose, following Cell.HTML: a raw colour
// arriving this way is caught by StaticChecks' own colour check, which reads
// style attributes (R-1.1, R-4.1). Forcing a fallback token would turn a loud
// failure into a quietly wrong colour.
func (l LegendItem) SwatchStyle() template.CSS {
	return template.CSS("background:" + l.Color) //nolint:gosec // a token reference; StaticChecks is the gate
}

// Tick is one y-axis tick mark.
type Tick struct {
	Value float64
	Label string // already formatted (R-1.2)
}

// Series is one line in a line chart. Color is assigned by series index inside
// LineChartSVG following R-4.6's fixed order, making a missing colour
// unrepresentable and the order structural rather than caller-remembered.
type Series struct {
	Label  string
	Values []float64
	EndRaw string // formatted real value at the last point, for the direct label
}

// LineChart is the input for a line chart: a rate over time (R-4.14).
type LineChart struct {
	Title   string // becomes the SVG's <title>; required (R-6.16)
	XLabels []string
	Series  []Series
	YTicks  []Tick
	Zero    bool // force the y-axis to start at zero
}

// seriesPalette is the fixed categorical palette (R-4.6, R-4.7). There is no
// fourth slot: a chart with ≥ 4 series fails CVD separation and is rejected.
// Colors are assigned by series index inside LineChartSVG, making R-4.6's
// "colour follows the entity, never cycled" structural.
var seriesPalette = [3]string{
	"var(--series-1)", // navy hue
	"var(--series-2)", // coral hue
	"var(--series-3)", // aqua hue
}

// LineChartSVG renders a line chart as inline SVG, hand-emitted with no library
// (R-6.15). Zero points returns an empty template.HTML; one point and degenerate
// domains (all values identical, all zero) each emit a valid <svg> with a
// <title> and no NaN, no Inf, and no empty d="" (Review Focus 1, 2).
func LineChartSVG(c LineChart) template.HTML {
	// Zero points: return empty HTML, the section renders its table alone
	// (Review Focus 1).
	if len(c.Series) == 0 || (len(c.Series) > 0 && len(c.Series[0].Values) == 0) {
		return ""
	}

	// Count total points across all series
	totalPoints := 0
	for _, s := range c.Series {
		totalPoints += len(s.Values)
	}
	if totalPoints == 0 {
		return ""
	}

	// Chart dimensions
	const (
		width    = 800
		height   = 400
		padLeft  = 60
		padRight = 120 // room for direct labels
		padTop   = 20
		padBot   = 40
	)

	plotWidth := width - padLeft - padRight
	plotHeight := height - padTop - padBot

	var b strings.Builder

	// svgOpen helper per modules.md § Charts, with the note that height="auto"
	// is not a valid attribute value and logs a console error. The style carries
	// the real sizing and the attribute is not emitted.
	b.WriteString(`<svg viewBox="0 0 `)
	b.WriteString(strconv.Itoa(width))
	b.WriteString(" ")
	b.WriteString(strconv.Itoa(height))
	b.WriteString(`" width="100%" role="img" style="display:block;max-width:100%;height:auto;overflow:visible">`)

	// <title> must be the first child element (R-6.16)
	b.WriteString("<title>")
	b.WriteString(template.HTMLEscapeString(c.Title))
	b.WriteString("</title>")

	// Compute y-domain. Guard degenerate cases: when max == min, widen the
	// domain by one unit rather than dividing by zero (Review Focus 2).
	yMin, yMax := math.Inf(1), math.Inf(-1)
	for _, s := range c.Series {
		for _, v := range s.Values {
			if v < yMin {
				yMin = v
			}
			if v > yMax {
				yMax = v
			}
		}
	}

	// Zero means "include zero in the domain", not "clamp the domain to zero".
	// Clamping drops a negative point below the plot box, and the SVG is
	// rendered with overflow:visible, so it draws over the page rather than
	// being hidden. A refund or credit in a cost series is ordinary data.
	// Zero must be included from whichever side it is missing: an all-positive
	// series needs yMin 0, and an all-negative series (a net-refund month)
	// needs yMax 0, or the zero tick renders outside the plot.
	if c.Zero {
		if yMin > 0 {
			yMin = 0
		}
		if yMax < 0 {
			yMax = 0
		}
	}

	// Degenerate domain: all values identical, or one point, or all zero.
	// Widen the domain so we never divide by zero.
	if yMax-yMin < 1e-9 {
		if yMax == 0 {
			yMin = 0
			yMax = 1
		} else {
			yMin = yMax - 1
		}
	}

	yRange := yMax - yMin

	// Draw gridlines and y-ticks
	b.WriteString(`<g stroke="var(--rule)" stroke-width="1">`)
	for _, tick := range c.YTicks {
		yPx := float64(padTop+plotHeight) - ((tick.Value-yMin)/yRange)*float64(plotHeight)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f"/>`,
			padLeft, yPx, padLeft+plotWidth, yPx)
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" text-anchor="end" dy="0.3em" fill="var(--muted)" font-size="12">%s</text>`,
			padLeft-8, yPx, template.HTMLEscapeString(tick.Label))
	}
	b.WriteString("</g>")

	// Draw x-labels
	if len(c.XLabels) > 0 {
		step := float64(plotWidth) / float64(len(c.XLabels)-1)
		if len(c.XLabels) == 1 {
			step = 0
		}
		for i, label := range c.XLabels {
			xPx := float64(padLeft) + float64(i)*step
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="var(--muted)" font-size="12">%s</text>`,
				xPx, height-padBot+20, template.HTMLEscapeString(label))
		}
	}

	// Draw each series. Colours are assigned by series index from the fixed
	// palette (R-4.6), making a missing colour unrepresentable.
	for si, s := range c.Series {
		if len(s.Values) == 0 {
			continue
		}

		// Assign colour by series index (R-4.6). Running out of slots is
		// detected by ValidateLineChart (R-4.7).
		color := seriesPalette[si%len(seriesPalette)]

		// Build path
		var path strings.Builder
		step := float64(plotWidth) / float64(len(s.Values)-1)
		if len(s.Values) == 1 {
			step = 0
		}

		for i, v := range s.Values {
			xPx := float64(padLeft) + float64(i)*step
			yPx := float64(padTop+plotHeight) - ((v-yMin)/yRange)*float64(plotHeight)

			if i == 0 {
				fmt.Fprintf(&path, "M%.1f,%.1f", xPx, yPx)
			} else {
				fmt.Fprintf(&path, "L%.1f,%.1f", xPx, yPx)
			}
		}

		// Stroke the path - 2px per modules.md § Charts
		pathD := path.String()
		if pathD != "" { // never emit empty d=""
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="2"/>`,
				pathD, color)
		}

		// Markers at each point, ≥ 8px per modules.md § Charts
		for i, v := range s.Values {
			xPx := float64(padLeft) + float64(i)*step
			yPx := float64(padTop+plotHeight) - ((v-yMin)/yRange)*float64(plotHeight)
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="%s"/>`,
				xPx, yPx, color)
		}

		// Direct label at the last point (R-4.16)
		if s.EndRaw != "" && len(s.Values) > 0 {
			lastIdx := len(s.Values) - 1
			xPx := float64(padLeft) + float64(lastIdx)*step
			yPx := float64(padTop+plotHeight) - ((s.Values[lastIdx]-yMin)/yRange)*float64(plotHeight)
			// Text wears text tokens, never a series colour (R-4.15)
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" dx="8" dy="0.3em" fill="var(--ink)" font-size="12">%s</text>`,
				xPx, yPx, template.HTMLEscapeString(s.EndRaw))
		}
	}

	b.WriteString("</svg>")

	return template.HTML(b.String()) //nolint:gosec // built from escaped strings and tokens
}

// ValidateLineChart checks a LineChart for violations. There is no fourth
// categorical slot: a chart with ≥ 4 series fails CVD separation and is
// rejected (R-4.7).
func ValidateLineChart(c LineChart) error {
	if len(c.Series) >= 4 {
		return errors.New("line chart has 4 or more series; there is no fourth categorical slot (R-4.7)")
	}
	return nil
}

// trackPx is the share bar's track width in pixels.
const trackPx = 100

// barWidthPx is value / max of the track, bounded to the track.
//
// A zero max gives zero width, never NaN. A negative value — a refund or a
// credit in a cost column — gives zero width rather than width:-6px, which is
// not a length a bar can have: the share is still written in the label, where
// the sign is readable. A value above max is held at the track for the same
// reason, since a bar wider than its own track reads as a layout defect.
func barWidthPx(value, max float64) float64 {
	if max <= 0 {
		return 0
	}
	switch px := (value / max) * trackPx; {
	case px < 0:
		return 0
	case px > trackPx:
		return trackPx
	default:
		return px
	}
}

// ShareBarCell returns a cell with a share bar: a horizontal bar with a label.
// The <em> carries the label and is what the exporter reads (modules.md § Cell
// kinds, Share bar row).
//
// Width is value / max * track in pixels; a zero max gives zero width, never
// NaN (Review Focus).
//
// Class is set here, not left to the caller. modules.md § Cell kinds specifies
// <td class="n"> for every drawn cell kind, and the class is not decoration:
// cellValue gates its numeric conversion on td.classList.contains('n'), so a
// report that forgets the line exports its share column as the string "6.7%"
// instead of 6.7 (R-7.7). Both call sites on this branch set it by hand, which
// is a trap rather than a convention.
func ShareBarCell(value, max float64, label string) Cell {
	html := fmt.Sprintf(`<span class="sb"><i style="width:%.0fpx"></i><em>%s</em></span>`,
		barWidthPx(value, max), template.HTMLEscapeString(label))

	return Cell{
		Class: "n",
		HTML:  template.HTML(html), //nolint:gosec // label is escaped
	}
}

// BarOnlyCell returns a cell with a bar and no text. The raw value goes into
// data-x so a cell whose value is drawn rather than written can still export
// (R-7.8). Class is "n" for the reason given on ShareBarCell: data-x is read
// through cellValue's numeric branch, which the class is what opens.
func BarOnlyCell(value, max float64) Cell {
	html := fmt.Sprintf(`<span class="sb"><i style="width:%.0fpx"></i></span>`,
		barWidthPx(value, max))

	return Cell{
		Class: "n",
		HTML:  template.HTML(html), //nolint:gosec // no user input
		DataX: fmt.Sprintf("%.1f", value),
	}
}

// SparklineCell returns a cell with a sparkline: a tiny line chart showing
// trend. Colour is decided by (direction, polarity) exactly as a KPI delta is,
// using the same two colours (modules.md § Sparkline).
//
// Sparklines carry no text and export as empty. That is correct where the
// months are already columns in the same row (modules.md § Cell kinds).
//
// Class is "n" here too, for the reason given on ShareBarCell: the kind class
// belongs to the kind, not to whoever remembers it at the call site.
func SparklineCell(values []float64, p Polarity) Cell {
	if len(values) == 0 {
		return Cell{Class: "n", HTML: ""}
	}

	const (
		w = 60
		h = 20
	)

	// Determine direction: last vs first
	direction := 0
	if values[len(values)-1] > values[0] {
		direction = 1
	} else if values[len(values)-1] < values[0] {
		direction = -1
	}

	// Colour from Tone(direction, polarity). Neutral is var(--muted).
	var stroke string
	tone := Tone(direction, p)
	switch tone {
	case "bad":
		stroke = "var(--coral-text)"
	case "good":
		stroke = "var(--aqua-text)"
	default:
		stroke = "var(--muted)"
	}

	// Compute y-domain
	yMin, yMax := values[0], values[0]
	for _, v := range values {
		if v < yMin {
			yMin = v
		}
		if v > yMax {
			yMax = v
		}
	}

	// Degenerate domain
	if yMax-yMin < 1e-9 {
		if yMax == 0 {
			yMin = 0
			yMax = 1
		} else {
			yMin = yMax - 1
		}
	}

	yRange := yMax - yMin

	// Build path
	var path strings.Builder
	step := float64(w) / float64(len(values)-1)
	if len(values) == 1 {
		step = 0
	}

	for i, v := range values {
		xPx := float64(i) * step
		yPx := h - ((v-yMin)/yRange)*float64(h)

		if i == 0 {
			fmt.Fprintf(&path, "M%.1f,%.1f", xPx, yPx)
		} else {
			fmt.Fprintf(&path, "L%.1f,%.1f", xPx, yPx)
		}
	}

	pathD := path.String()
	if pathD == "" {
		return Cell{Class: "n", HTML: ""}
	}

	svg := fmt.Sprintf(`<svg viewBox="0 0 %d %d" width="%d" height="%d" style="display:inline-block;vertical-align:middle"><path d="%s" fill="none" stroke="%s" stroke-width="1.5"/></svg>`,
		w, h, w, h, pathD, stroke)

	return Cell{
		Class: "n",
		HTML:  template.HTML(svg), //nolint:gosec // built from tokens and computed values
	}
}

// ── view model ──────────────────────────────────────────────────────────────

// figureVM is what section_figure.html executes against. The cap and legend
// are optional; the table is required (enforced by Validate). SVG is rendered
// here by calling LineChartSVG, which is what makes ValidateLineChart reachable
// from Validate(Report).
type figureVM struct {
	Title  string
	Cap    string
	SVG    template.HTML
	Legend []LegendItem
	Table  *Table // nil is a Validate violation, never rendered
}

// ViewModel converts a Figure into the shape the partial renders. It calls
// LineChartSVG to render the chart, and builds the legend from the series
// labels and the fixed palette (R-4.6, R-4.16).
func (f Figure) ViewModel() figureVM {
	vm := figureVM{
		Title: f.Title,
		Cap:   f.Cap,
		Table: f.Table,
	}

	// Render the chart if present. A nil Chart, or one whose series have no
	// points, renders the table alone (the no-data path).
	if f.Chart != nil {
		vm.SVG = LineChartSVG(*f.Chart)

		// Build legend from series labels and the fixed palette (R-4.16).
		// For ≥ 2 series a legend is required; the caller must pass Chart.
		if len(f.Chart.Series) >= 2 {
			vm.Legend = make([]LegendItem, len(f.Chart.Series))
			for i, s := range f.Chart.Series {
				vm.Legend[i] = LegendItem{
					Label: s.Label,
					Color: seriesPalette[i%len(seriesPalette)],
				}
			}
		}
	}

	// Use caller-supplied legend if one was provided (for future chart types
	// that may have different legend needs).
	if len(f.Legend) > 0 {
		vm.Legend = f.Legend
	}

	return vm
}
