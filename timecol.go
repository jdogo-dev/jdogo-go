package jdogo

import "fmt"

// Time columns (spec 2.2, '+t' and '+t3'): canonical UTC timestamps stored as differences in seconds or
// milliseconds. Integer calendar arithmetic (proleptic Gregorian, UTC), identical in every SDK, so a
// timestamp always comes back as the exact same string. The time package is not used: it accepts and
// normalizes too much.

const (
	unitSeconds = 0 // '+t':  YYYY-MM-DDTHH:MM:SSZ
	unitMillis  = 3 // '+t3': YYYY-MM-DDTHH:MM:SS.sssZ
)

var (
	timeMinSeconds = daysFromCivil(1, 1, 1) * 86400
	timeMaxSeconds = daysFromCivil(9999, 12, 31)*86400 + 86399
	daysInMonth    = [12]int64{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
)

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func daysFromCivil(y, m, d int64) int64 {
	if m <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400
	mp := m + 9
	if m > 2 {
		mp = m - 3
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilFromDays(z int64) (y, m, d int64) {
	z += 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = doy - (153*mp+2)/5 + 1
	m = mp - 9
	if mp < 10 {
		m = mp + 3
	}
	y = yoe + era*400
	if m <= 2 {
		y++
	}
	return y, m, d
}

// parseTimestamp reads a canonical UTC timestamp: seconds since 1970 for 'YYYY-MM-DDTHH:MM:SSZ'
// (unit 0) or milliseconds for 'YYYY-MM-DDTHH:MM:SS.sssZ' (unit 3). ok is false for anything else,
// including dates that do not exist, leap seconds and the year 0000.
func parseTimestamp(s string) (unit int, value int64, ok bool) {
	switch len(s) {
	case 20:
		unit = unitSeconds
	case 24:
		unit = unitMillis
	default:
		return 0, 0, false
	}
	shape := "dddd-dd-ddTdd:dd:ddZ"
	if unit == unitMillis {
		shape = "dddd-dd-ddTdd:dd:dd.dddZ"
	}
	for i := 0; i < len(s); i++ {
		if shape[i] == 'd' {
			if !isAsciiDigit(s[i]) {
				return 0, 0, false
			}
		} else if s[i] != shape[i] {
			return 0, 0, false
		}
	}
	num := func(from, to int) int64 {
		var n int64
		for _, c := range []byte(s[from:to]) {
			n = n*10 + int64(c-'0')
		}
		return n
	}
	y, mo, d := num(0, 4), num(5, 7), num(8, 10)
	h, mi, sec := num(11, 13), num(14, 16), num(17, 19)
	if y < 1 || mo < 1 || mo > 12 || h > 23 || mi > 59 || sec > 59 {
		return 0, 0, false
	}
	dim := daysInMonth[mo-1]
	if mo == 2 && y%4 == 0 && (y%100 != 0 || y%400 == 0) {
		dim = 29
	}
	if d < 1 || d > dim {
		return 0, 0, false
	}
	seconds := daysFromCivil(y, mo, d)*86400 + h*3600 + mi*60 + sec
	if unit == unitSeconds {
		return unit, seconds, true
	}
	return unit, seconds*1000 + num(20, 23), true
}

// formatTimestamp writes a '+t' (unit 0) or '+t3' (unit 3) value back as its canonical string; ok is
// false outside the years 0001 to 9999.
func formatTimestamp(unit int, value int64) (string, bool) {
	seconds, millis := value, int64(0)
	if unit == unitMillis {
		seconds, millis = floorDiv(value, 1000), value-floorDiv(value, 1000)*1000
	}
	if seconds < timeMinSeconds || seconds > timeMaxSeconds {
		return "", false
	}
	days := floorDiv(seconds, 86400)
	rem := seconds - days*86400
	y, m, d := civilFromDays(days)
	out := fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d", y, m, d, rem/3600, rem/60%60, rem%60)
	if unit == unitMillis {
		return out + fmt.Sprintf(".%03dZ", millis), true
	}
	return out + "Z", true
}

// timeColumn returns the unit and values when every value is a canonical timestamp of the same precision.
func timeColumn(vals []any) (unit int, values []int64, ok bool) {
	values = make([]int64, len(vals))
	for i, v := range vals {
		s, isStr := v.(string)
		if !isStr {
			return 0, nil, false
		}
		u, t, good := parseTimestamp(s)
		if !good || (i > 0 && u != unit) {
			return 0, nil, false
		}
		unit, values[i] = u, t
	}
	return unit, values, len(vals) > 0
}
