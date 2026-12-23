package docextract

import (
	"strconv"
	"strings"
	"time"
)

// numberFormat is what a cell's number stands for, as far as it matters to a reader of the text.
type numberFormat int

const (
	formatPlain numberFormat = iota
	formatDate
	formatTime
	formatDateTime
	formatDuration // hours that go past 24
)

// dateSystem is the day a workbook counts dates from.
type dateSystem int

const (
	date1900 dateSystem = iota
	date1904            // workbooks from old Macs
)

// builtinNumberFormat is the format of an id that has no code in the file.
func builtinNumberFormat(id string) numberFormat {
	switch n := atoi(id); {
	case n >= 14 && n <= 17, n >= 27 && n <= 31, n == 36, n >= 50 && n <= 58:
		return formatDate
	case n >= 18 && n <= 21, n >= 32 && n <= 35, n == 45, n == 47:
		return formatTime
	case n == 22:
		return formatDateTime
	case n == 46:
		return formatDuration
	}
	return formatPlain
}

// parseNumberFormat reads a format code such as "yyyy-mm-dd" or `#,##0 "days"`.
func parseNumberFormat(code string) numberFormat {
	code = strings.ToLower(code)
	var day, clock, month bool
	for i := 0; i < len(code); i++ {
		switch c := code[i]; c {
		case ';': // what follows is for negative numbers and zero
			i = len(code)
		case '\\', '_', '*': // the next character is shown as it is
			i++
		case '"':
			end := strings.IndexByte(code[i+1:], '"')
			if end < 0 {
				i = len(code)
				break
			}
			i += end + 1
		case '[':
			end := strings.IndexByte(code[i:], ']')
			if end < 0 {
				i = len(code)
				break
			}
			if in := code[i+1 : i+end]; in != "" && (strings.Trim(in, "h") == "" || strings.Trim(in, "m") == "" || strings.Trim(in, "s") == "") {
				return formatDuration
			}
			i += end // a colour, a condition or a language
		case 'y', 'd':
			day = true
		case 'h', 's':
			clock = true
		case 'm':
			month = true
		case 'g': // "General", which has an e of its own, or an era
			if strings.HasPrefix(code[i:], "general") {
				i += len("general") - 1
			}
		}
	}
	switch {
	case day && clock:
		return formatDateTime
	case clock:
		return formatTime
	case day || month:
		return formatDate
	}
	return formatPlain
}

// maxSerial is 9999-12-31, the last date Excel has.
const maxSerial = 2958465

// formatNumber writes a stored number: dates and times in ISO form, other numbers to the 15 digits
// Excel shows, so 0.1+0.2 reads 0.3.
func formatNumber(value string, f numberFormat, dates dateSystem) string {
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n != n {
		return oneLine(value)
	}
	if f == formatPlain || n < 0 || n > maxSerial {
		if len(value) <= 15 {
			return value
		}
		short, _ := strconv.ParseFloat(strconv.FormatFloat(n, 'g', 15, 64), 64)
		if short > 1e15 || short < -1e15 {
			return strconv.FormatFloat(short, 'g', -1, 64)
		}
		return strconv.FormatFloat(short, 'f', -1, 64)
	}
	days := int(n)
	seconds := int((n-float64(days))*86400 + 0.5)
	if f == formatDuration {
		seconds += days * 86400
		return strconv.Itoa(seconds/3600) + time.Unix(int64(seconds%3600), 0).UTC().Format(":04:05")
	}
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	switch {
	case dates == date1904:
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	case days < 60: // Excel has a 29 February 1900, which there was not
		base = base.AddDate(0, 0, 1)
	}
	t := base.AddDate(0, 0, days).Add(time.Duration(seconds) * time.Second)
	switch {
	case f == formatTime && days == 0:
		return t.Format("15:04:05")
	case f == formatDate && seconds == 0:
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04:05")
}
