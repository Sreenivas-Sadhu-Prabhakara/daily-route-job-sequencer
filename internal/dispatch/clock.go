package dispatch

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Clock is a time of day in whatever local time the dispatcher's own machine
// keeps.
//
// It is stored as whole minutes since midnight PLUS ONE, so that the zero value
// of the type — what a struct literal leaves behind, and what a decoded JSON
// body with the field missing leaves behind — means "nobody gave a time"
// rather than midnight. A tool that cannot tell those two apart will report a
// job as having started at midnight because the field was never filled in, and
// that is not a theoretical worry: it is the first bug the tests for this
// package caught. Every arithmetic operation in
// this tool — travel, job duration, waiting for a window to open, drift
// against a promised arrival — is addition and subtraction of whole minutes on
// this type. Nothing here is a floating point number, so no estimate drifts by
// a fraction of a minute on the way through.
//
// A day plan is a single calendar day. A shift that crosses midnight is not
// modelled; see Validate below.
type Clock int

// ClockUnset marks a time nobody has given, and is the zero value of the type.
const ClockUnset Clock = 0

// MinutesPerDay is one past the last minute of a day.
const MinutesPerDay = 24 * 60

// NewClock builds a time of day from whole minutes since midnight.
func NewClock(minutesSinceMidnight int) Clock { return Clock(minutesSinceMidnight + 1) }

// Minutes is the time of day as whole minutes since midnight. It is only
// meaningful when Set reports true.
func (c Clock) Minutes() int { return int(c) - 1 }

// Set reports whether a time was actually given.
func (c Clock) Set() bool { return c > 0 }

// String renders HH:MM, or an empty string when nothing was given.
func (c Clock) String() string {
	if !c.Set() {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", c.Minutes()/60, c.Minutes()%60)
}

// Plus adds minutes, keeping an unset time unset. Adding to the stored value
// is correct under the plus-one representation: the offset cancels.
func (c Clock) Plus(minutes int) Clock {
	if !c.Set() {
		return ClockUnset
	}
	return c + Clock(minutes)
}

// Later reports whether c is after other. An unset time is never later.
func (c Clock) Later(other Clock) bool {
	if !c.Set() || !other.Set() {
		return false
	}
	return c > other
}

// MarshalJSON writes "HH:MM", or "" when nothing was given.
func (c Clock) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// UnmarshalJSON accepts "HH:MM", "H:MM" or "" (meaning not given). A number is
// also accepted so a hand-edited data file holding raw minutes still loads.
func (c *Clock) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "null" {
		*c = ClockUnset
		return nil
	}
	if len(trimmed) > 0 && trimmed[0] != '"' {
		minutes, err := strconv.Atoi(trimmed)
		if err != nil {
			return fmt.Errorf("%s is not a time of day", trimmed)
		}
		*c = NewClock(minutes)
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	parsed, err := ParseClock(text)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// ParseClock reads HH:MM. An empty string is not an error: it means the time
// was not given, which is a thing this tool has to be able to say.
func ParseClock(text string) (Clock, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return ClockUnset, nil
	}
	hour, minute, found := strings.Cut(text, ":")
	if !found {
		return ClockUnset, fmt.Errorf("%q is not a time of day — write it as HH:MM, such as 09:30", text)
	}
	h, errHour := strconv.Atoi(strings.TrimSpace(hour))
	m, errMinute := strconv.Atoi(strings.TrimSpace(minute))
	if errHour != nil || errMinute != nil {
		return ClockUnset, fmt.Errorf("%q is not a time of day — write it as HH:MM, such as 09:30", text)
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return ClockUnset, fmt.Errorf("%q is not a time of day on a 24-hour clock", text)
	}
	return NewClock(h*60 + m), nil
}

// MustClock is for tests and fixed defaults only.
func MustClock(text string) Clock {
	parsed, err := ParseClock(text)
	if err != nil {
		panic(err)
	}
	return parsed
}

// Date is a plain calendar date with no time and no timezone, the day a plan
// is for.
type Date struct {
	Year  int        `json:"-"`
	Month time.Month `json:"-"`
	Day   int        `json:"-"`
}

// NewDate builds a date.
func NewDate(year int, month time.Month, day int) Date {
	return Date{Year: year, Month: month, Day: day}
}

// Today is the day on the machine the tool is running on.
func Today() Date {
	now := time.Now()
	return NewDate(now.Year(), now.Month(), now.Day())
}

// Zero reports whether no date was given.
func (d Date) Zero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// Equal compares two dates.
func (d Date) Equal(other Date) bool { return d == other }

func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Date) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	parsed, err := ParseDate(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// ParseDate reads YYYY-MM-DD. An empty string means no date was given.
func ParseDate(text string) (Date, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Date{}, nil
	}
	parsed, err := time.Parse("2006-01-02", text)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date — write it as YYYY-MM-DD", text)
	}
	return NewDate(parsed.Year(), parsed.Month(), parsed.Day()), nil
}

// NowClock is the current time of day on this machine, rounded down to the
// minute.
func NowClock() Clock {
	now := time.Now()
	return NewClock(now.Hour()*60 + now.Minute())
}
