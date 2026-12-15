package billing

import (
	"fmt"
	"strings"
	"time"
)

// Day is a calendar date with no time and no zone, written yyyy-mm-dd. An
// invoice date is a day, not an instant: nothing about it changes when the
// laptop crosses a time zone.
type Day struct {
	Year  int
	Month time.Month
	Date  int
}

// NewDay builds a day.
func NewDay(year int, month time.Month, date int) Day { return Day{year, month, date} }

// Today is the local calendar day.
func Today() Day {
	now := time.Now()
	return Day{now.Year(), now.Month(), now.Day()}
}

// Zero reports whether a day was never set.
func (d Day) Zero() bool { return d.Year == 0 && d.Month == 0 && d.Date == 0 }

func (d Day) String() string {
	if d.Zero() {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Date)
}

// MarshalJSON writes a day as "yyyy-mm-dd", or null when it was never set, so
// an absent date in the data file stays absent rather than becoming year nought.
func (d Day) MarshalJSON() ([]byte, error) {
	if d.Zero() {
		return []byte(`""`), nil
	}
	return []byte(`"` + d.String() + `"`), nil
}

// UnmarshalJSON reads "yyyy-mm-dd" or an empty string.
func (d *Day) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if text == "null" || strings.TrimSpace(text) == "" {
		*d = Day{}
		return nil
	}
	parsed, err := ParseDay(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// ParseDay reads yyyy-mm-dd. An empty string is the zero day and not an error,
// because plenty of dates in this tool are legitimately not yet known. A date
// that does not exist — 2026-02-30 — is refused rather than rolled forward,
// which is what time.Parse would do with ParseInLocation's lenient cousin.
func ParseDay(raw string) (Day, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return Day{}, nil
	}
	parsed, err := time.Parse("2006-01-02", text)
	if err != nil {
		return Day{}, fmt.Errorf("%q is not a date written as yyyy-mm-dd", text)
	}
	out := Day{parsed.Year(), parsed.Month(), parsed.Day()}
	if out.String() != text {
		return Day{}, fmt.Errorf("%q is not a real date", text)
	}
	return out, nil
}

func (d Day) time() time.Time {
	return time.Date(d.Year, d.Month, d.Date, 0, 0, 0, 0, time.UTC)
}

// Before reports whether d falls before other.
func (d Day) Before(other Day) bool { return d.time().Before(other.time()) }

// After reports whether d falls after other.
func (d Day) After(other Day) bool { return other.Before(d) }

// DaysUntil counts whole days from d to other; negative when other is earlier.
func (d Day) DaysUntil(other Day) int {
	return int(other.time().Sub(d.time()).Hours() / 24)
}

// FinancialYear is the Indian financial year a day falls in, written the way
// GST documents write it: 2026-27 for 1 April 2026 to 31 March 2027. The
// invoice-numbering rule runs on this year, not on the calendar year.
func (d Day) FinancialYear() string {
	if d.Zero() {
		return ""
	}
	start := d.Year
	if d.Month < time.April {
		start--
	}
	return fmt.Sprintf("%04d-%02d", start, (start+1)%100)
}
