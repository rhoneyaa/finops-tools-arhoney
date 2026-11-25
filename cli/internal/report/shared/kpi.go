package shared

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	sfmt "github.com/openshift-online/finops-tools/cli/internal/report/shared/format"
)

// KPI is a value contract and carries exactly these fields (R-6.2).
// It is usable for cost, count, percentage and unit-cost KPIs alike (R-6.1).
type KPI struct {
	Label      string
	Value      string      // already formatted; "" means no value (R-6.2, formatting.md § 5)
	Unit       string      // optional suffix shown in the sub-line
	Sub        string      // secondary line under the value
	Comparison *Comparison // optional delta
	Polarity   Polarity    // drives the tone (R-4.5)
	Why        string      // ONE plain sentence for a finance reader (R-6.4)
}

// KPIRow is the view model for the section_kpis partial.
type KPIRow struct {
	KPIs []KPI
}

// kpiVM is the per-KPI wrapper that carries the computed tone class and
// popover ID. The tone is derived once in Go rather than in the template,
// so the template cannot branch on sign and cannot call Tone itself (which
// is how R-1.2 gets violated quietly).
type kpiVM struct {
	KPI
	ToneClass string // "bad", "good", or "" — the result of Tone(direction, polarity)
	PopID     string // unique popover id: slug of label + index
	HasValue  bool   // false when Value is empty; drives the .na class
}

// ViewModel converts a KPIRow into a slice of kpiVM, computing the tone class
// and popover ID for each KPI. The tone is computed here rather than in the
// template so the template cannot re-derive it incorrectly.
func (r KPIRow) ViewModel() []kpiVM {
	vms := make([]kpiVM, len(r.KPIs))
	for i, k := range r.KPIs {
		vm := kpiVM{
			KPI:      k,
			HasValue: k.Value != "",
		}

		// Derive the tone class from (direction, polarity).
		// A KPI with no value takes no tone at all (modules.md § KPI row).
		if vm.HasValue && k.Comparison != nil {
			vm.ToneClass = Tone(k.Comparison.Direction(), k.Polarity)
		}

		// Derive the popover ID from the label + index, so two KPIs whose
		// labels differ only in case or punctuation cannot collide.
		if k.Why != "" {
			vm.PopID = slugifyLabel(k.Label, i)
		}

		vms[i] = vm
	}
	return vms
}

// slugifyLabel converts a KPI label into a valid HTML id fragment by keeping
// only letters, digits and hyphens, then appending the index to ensure
// uniqueness. Two labels that differ only in case or punctuation will produce
// the same slug, so the index is required.
func slugifyLabel(label string, index int) string {
	var b strings.Builder
	b.WriteString("pop-")

	// Keep only alphanumeric and convert spaces/punctuation to hyphens
	prevHyphen := false
	for _, r := range label {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			prevHyphen = false
		} else if !prevHyphen && b.Len() > 4 { // skip leading hyphens after "pop-"
			b.WriteRune('-')
			prevHyphen = true
		}
	}

	// Append the index to ensure uniqueness
	b.WriteRune('-')
	b.WriteString(strconv.Itoa(index))

	// Clean up any trailing hyphen before the index
	s := b.String()
	s = regexp.MustCompile(`-+`).ReplaceAllString(s, "-") // collapse multiple hyphens
	return s
}

// DisplayValue returns the value to render: the KPI's formatted value if it
// has one, or the absent-value character (—) if it doesn't.
func (vm kpiVM) DisplayValue() string {
	if vm.HasValue {
		return vm.Value
	}
	return sfmt.Absent
}

// CSSClasses returns the space-separated class list for the .kpi element:
// always "kpi", plus "na" when the value is absent.
func (vm kpiVM) CSSClasses() string {
	if vm.HasValue {
		return "kpi"
	}
	return "kpi na"
}

// AriaLabel returns the aria-label for the provenance button, naming the
// metric so a screen reader announces which KPI the button applies to.
func (vm kpiVM) AriaLabel() string {
	return "How " + vm.Label + " is computed"
}
