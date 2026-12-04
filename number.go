package jdogo

import (
	"math"
	"strconv"
	"strings"
)

// shortestDigits returns the shortest decimal digits that read back as |x|, and the exponent n with
// |x| = 0.d1d2... × 10^n. x must be finite and not zero.
func shortestDigits(x float64) (digits string, n int) {
	s := strconv.FormatFloat(math.Abs(x), 'e', -1, 64) // d.ddde±XX
	mant, exp, _ := strings.Cut(s, "e")
	e, _ := strconv.Atoi(exp)
	return strings.Replace(mant, ".", "", 1), e + 1
}

// esNumber spells a finite float as ECMAScript's Number.prototype.toString does: a plain decimal when
// 1e-7 <= |x| < 1e21, otherwise d.ddde+N / d.ddde-N (spec 2.3 rule 1.3).
func esNumber(x float64) string {
	if x == 0 {
		return "0"
	}
	ds, n := shortestDigits(x)
	k := len(ds)
	sign := ""
	if x < 0 {
		sign = "-"
	}
	switch {
	case k <= n && n <= 21:
		return sign + ds + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + ds[:n] + "." + ds[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + ds
	}
	e := n - 1
	out := sign + ds[:1]
	if k > 1 {
		out += "." + ds[1:]
	}
	if e >= 0 {
		return out + "e+" + strconv.Itoa(e)
	}
	return out + "e-" + strconv.Itoa(-e)
}

// javaDouble spells a float as Java's Double.toString does: a plain decimal with at least one fraction
// digit when 1e-3 <= |x| < 1e7, otherwise d.dddE<exp>. The readable encoder writes floats this way.
func javaDouble(x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return "null"
	}
	if x == 0 {
		if math.Signbit(x) {
			return "-0.0"
		}
		return "0.0"
	}
	ds, n := shortestDigits(x)
	ds = strings.TrimRight(ds, "0")
	if ds == "" {
		ds = "0"
	}
	sign := ""
	if x < 0 {
		sign = "-"
	}
	if a := math.Abs(x); a >= 1e-3 && a < 1e7 {
		switch {
		case n <= 0:
			return sign + "0." + strings.Repeat("0", -n) + ds
		case n >= len(ds):
			return sign + ds + strings.Repeat("0", n-len(ds)) + ".0"
		default:
			return sign + ds[:n] + "." + ds[n:]
		}
	}
	frac := ds[1:]
	if frac == "" {
		frac = "0"
	}
	return sign + ds[:1] + "." + frac + "E" + strconv.Itoa(n-1)
}

// wholeUnder1e15 reports a float with no fraction and magnitude below 10^15, which writers spell as an
// integer (spec 2.3 rule 1.1).
func wholeUnder1e15(x float64) bool {
	return x == math.Trunc(x) && math.Abs(x) < 1e15
}

// dropLeadingZero writes '0.5' as '.5' and '-0.5' as '-.5' (spec 2.1 rule 5.6).
func dropLeadingZero(s string) string {
	if strings.HasPrefix(s, "0.") {
		return s[1:]
	}
	if strings.HasPrefix(s, "-0.") {
		return "-" + s[2:]
	}
	return s
}

// compactFloat is a float in a compact document: NaN and infinities as null (spec 2.1 rule 5.4), whole
// numbers below 10^15 as integers with -0 as 0, anything else in ECMAScript spelling without the
// leading zero.
func compactFloat(x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return "null"
	}
	if wholeUnder1e15(x) {
		return strconv.FormatInt(int64(x), 10)
	}
	return dropLeadingZero(esNumber(x))
}
