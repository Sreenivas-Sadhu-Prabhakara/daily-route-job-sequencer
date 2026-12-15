package dispatch

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	cases := []struct {
		in      string
		want    Clock
		wantErr bool
	}{
		{"00:00", NewClock(0), false},
		{"09:30", NewClock(570), false},
		{"9:30", NewClock(570), false},
		{" 23:59 ", NewClock(1439), false},
		{"", ClockUnset, false},
		{"24:00", ClockUnset, true},
		{"09:60", ClockUnset, true},
		{"930", ClockUnset, true},
		{"nine", ClockUnset, true},
		{"-1:00", ClockUnset, true},
	}
	for _, c := range cases {
		got, err := ParseClock(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseClock(%q) should have been refused", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseClock(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseClock(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

// An unset time must stay distinguishable from midnight all the way through
// JSON, because a job that "started at 00:00" is a very different claim from a
// job nobody has started.
func TestUnsetClockIsNotMidnight(t *testing.T) {
	if ClockUnset.Set() {
		t.Fatal("the unset clock reports itself as set")
	}
	if NewClock(0).String() != "00:00" {
		t.Fatalf("midnight rendered as %q", NewClock(0).String())
	}
	// The zero value of the type is "nobody gave a time", not midnight: a
	// struct literal or a JSON body with the field missing must not read as a
	// job that started at 00:00.
	var zero Clock
	if zero.Set() {
		t.Fatal("the zero value of Clock reports itself as a real time")
	}
	if ClockUnset.String() != "" {
		t.Fatalf("an unset time rendered as %q", ClockUnset.String())
	}

	type holder struct {
		A Clock `json:"a"`
		B Clock `json:"b"`
	}
	raw, err := json.Marshal(holder{A: ClockUnset, B: NewClock(0)})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"a":"","b":"00:00"}` {
		t.Fatalf("round trip wrote %s", raw)
	}
	var back holder
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.A.Set() || back.B != NewClock(0) {
		t.Fatalf("round trip gave %+v", back)
	}
}

func TestClockArithmeticKeepsUnsetUnset(t *testing.T) {
	if ClockUnset.Plus(30).Set() {
		t.Error("adding minutes to an unset time invented one")
	}
	if MustClock("09:00").Plus(90) != MustClock("10:30") {
		t.Error("09:00 plus 90 minutes is not 10:30")
	}
	if ClockUnset.Later(MustClock("09:00")) || MustClock("09:00").Later(ClockUnset) {
		t.Error("an unset time compared as a real one")
	}
}

func TestParseDate(t *testing.T) {
	got, err := ParseDate("2026-01-20")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(NewDate(2026, time.January, 20)) {
		t.Fatalf("got %s", got)
	}
	if got.String() != "2026-01-20" {
		t.Fatalf("rendered %q", got.String())
	}
	empty, err := ParseDate("")
	if err != nil || !empty.Zero() {
		t.Fatalf("an empty date should be no date: %v %v", empty, err)
	}
	if _, err := ParseDate("20-01-2026"); err == nil {
		t.Error("a day-first date should be refused rather than guessed at")
	}
}
