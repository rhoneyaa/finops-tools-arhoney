package format

import (
	"math"
	"strconv"
	"strings"
)

const Minus = "−"  // U+2212 MINUS SIGN, not U+002D HYPHEN-MINUS
const Absent = "—" // U+2014 EM DASH for absent values

// group inserts thousands separators into a string of digits.
func group(s string) string {
	n := len(s)
	if n <= 3 {
		return s
	}
	var b strings.Builder
	head := n % 3
	if head > 0 {
		b.WriteString(s[:head])
	}
	for i := head; i < n; i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func whole(v float64) string { return strconv.FormatFloat(math.Round(v), 'f', 0, 64) }

// A zero change wears no sign. "+0" reads as a rise that happened to be small;
// "0" reads as nothing happened, which is what it is. Rounding decides this,
// not the raw value, so a delta of 0.4 clusters prints "0" and not "+0".
func sign(v float64) string {
	switch {
	case v < 0:
		return Minus
	case v > 0:
		return "+"
	}
	return ""
}

// Signed swaps a LEADING ASCII hyphen for a true minus, and touches nothing
// else: a hyphen inside a date or an identifier stays ASCII (§ 6).
func Signed(s string) string {
	if strings.HasPrefix(s, "-") {
		return Minus + s[1:]
	}
	return s
}

// Money is MAGNITUDE ONLY. Use SMoney for anything that can be negative.
func Money(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e9:
		return "$" + strconv.FormatFloat(a/1e9, 'f', 2, 64) + "B"
	case a >= 1e6:
		return "$" + strconv.FormatFloat(a/1e6, 'f', 2, 64) + "M"
	case a >= 1e3:
		return "$" + group(whole(a/1e3)) + "K"
	default:
		return "$" + whole(a)
	}
}

func SMoney(v float64) string { return sign(math.Round(v)) + Money(v) }

// USD is MAGNITUDE ONLY. Use SUSD for anything that can be negative.
func USD(v float64) string { return "$" + group(whole(math.Abs(v))) }

func SUSD(v float64) string { return sign(math.Round(v)) + USD(v) }

// minusOnly is the sign a quantity wears when a minus is meaningful but a
// plus is noise. Rounding decides it, so a cost line of −$0.40 prints "$0"
// rather than "−$0": a figure that rounds to nothing did not go negative on
// screen, whatever it did in the data.
func minusOnly(v float64) string {
	if math.Round(v) < 0 {
		return Minus
	}
	return ""
}

// Amount formats an exact figure that may legitimately be negative — a cost
// line carrying a refund, a credit or a Savings Plans negation. Cost Explorer
// returns those unfiltered, so a per-service breakdown has them routinely.
//
// Neither existing formatter fits: USD is magnitude-only and silently prints
// −$1,204 as $1,204, while SUSD writes "+$1,204" for an ordinary amount and a
// plus on a plain amount column is noise. formatting.md § 2's table has no
// entry for this case; it is recorded as an upstream gap, and this pair fills
// it locally until the spec has one.
func Amount(v float64) string { return minusOnly(v) + USD(v) }

// AmountCompact is Amount at Money's magnitude thresholds, for dense columns
// and chart axis labels.
func AmountCompact(v float64) string { return minusOnly(v) + Money(v) }

func Pct(v float64, dp int) string {
	return Signed(strconv.FormatFloat(v, 'f', dp, 64)) + "%"
}

func SPct(v float64, dp int) string {
	r := roundTo(v, dp)
	return sign(r) + strconv.FormatFloat(math.Abs(r), 'f', dp, 64) + "%"
}

func roundTo(v float64, dp int) float64 {
	p := math.Pow(10, float64(dp))
	return math.Round(v*p) / p
}

func Count(v float64) string { return group(whole(math.Abs(v))) }

func SCount(v float64) string { return sign(math.Round(v)) + Count(v) }

// Compact is like Money but for non-currency magnitudes. Departs from formatting.md § 4
// in the K and default cases: the reference implementation passes a signed value to group(),
// which adds a thousands comma immediately after the sign, rendering e.g. "-,412"
// instead of "-412". This fixes that upstream defect to avoid visual parsing errors.
func Compact(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e9:
		return Signed(strconv.FormatFloat(v/1e9, 'f', 2, 64)) + "B"
	case a >= 1e6:
		return Signed(strconv.FormatFloat(v/1e6, 'f', 2, 64)) + "M"
	case a >= 1e3:
		s := ""
		if math.Round(v/1e3) < 0 {
			s = Minus
		}
		return s + group(whole(a/1e3)) + "K"
	default:
		s := ""
		if math.Round(v) < 0 {
			s = Minus
		}
		return s + group(whole(a))
	}
}
