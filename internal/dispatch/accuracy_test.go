package dispatch

import (
	"strings"
	"testing"
)

func capture(t *testing.T, r *Register, id, zone, service string, estimate int, start, stop string) {
	t.Helper()
	addJob(t, r, Job{ID: id, Zone: zone, Service: service, Minutes: estimate})
	if _, err := r.Start(id, MustClock(start)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stop(id, MustClock(stop)); err != nil {
		t.Fatal(err)
	}
}

func findAccuracy(rows []Accuracy, service string) (Accuracy, bool) {
	for _, row := range rows {
		if row.Service == service {
			return row, true
		}
	}
	return Accuracy{}, false
}

// The captured times are the only facts on the board and their job is to
// correct the dispatcher's own estimate.
func TestAccuracyComparesActualAgainstEstimate(t *testing.T) {
	r := fixture(t)
	capture(t, r, "j1", "north", "ac-service", 60, "09:00", "10:30") // 90
	capture(t, r, "j2", "north", "ac-service", 60, "11:00", "12:10") // 70
	capture(t, r, "j3", "north", "ac-service", 60, "13:00", "13:50") // 50

	row, found := findAccuracy(r.AccuracyByService(), "ac-service")
	if !found {
		t.Fatal("no row for the service type")
	}
	if row.Jobs != 3 {
		t.Fatalf("%d jobs", row.Jobs)
	}
	if row.MeanMin != 70 || row.Shortest != 50 || row.Longest != 90 {
		t.Fatalf("mean %d, range %d–%d", row.MeanMin, row.Shortest, row.Longest)
	}
	if row.Difference != 10 || row.Over != 2 {
		t.Fatalf("difference %d, over %d", row.Difference, row.Over)
	}
	if row.Unknown {
		t.Fatal("a service type with three finished calls was reported as having no data")
	}
	for _, want := range []string{"70", "60", "raising the estimate to 70"} {
		if !strings.Contains(row.Advice, want) {
			t.Fatalf("advice %q does not mention %q", row.Advice, want)
		}
	}
	if !strings.Contains(row.Advice, "thin evidence") {
		t.Fatalf("three calls is thin evidence and the advice should say so: %q", row.Advice)
	}
}

// No data is not the same statement as "the estimate is right", and this tool
// must not let the second be read off the first.
func TestAServiceTypeWithNoCapturedCallsSaysSo(t *testing.T) {
	r := fixture(t)
	row, found := findAccuracy(r.AccuracyByService(), "ac-service")
	if !found {
		t.Fatal("the service type vanished because nothing had been captured under it")
	}
	if !row.Unknown {
		t.Fatal("a service type with no finished calls was not marked unknown")
	}
	if row.Jobs != 0 || row.MeanMin != 0 || row.Difference != 0 {
		t.Fatalf("figures were invented: %+v", row)
	}
	if !strings.Contains(row.Advice, "nothing to check the estimate against") {
		t.Fatalf("advice is %q", row.Advice)
	}
}

func TestRoundedMeanRoundsHalfAwayFromZero(t *testing.T) {
	cases := []struct{ total, count, want int }{
		{0, 0, 0},
		{3, 2, 2}, // 1.5 → 2
		{5, 2, 3}, // 2.5 → 3
		{7, 2, 4}, // 3.5 → 4
		{210, 3, 70},
		{-3, 2, -2},
		{100, 3, 33}, // 33.33 → 33
		{200, 3, 67}, // 66.67 → 67
	}
	for _, c := range cases {
		if got := roundedMean(c.total, c.count); got != c.want {
			t.Errorf("roundedMean(%d, %d) = %d, want %d", c.total, c.count, got, c.want)
		}
	}
}

// Calls captured without a service type still happened and their minutes are
// still worth seeing.
func TestCallsWithNoServiceTypeAreStillCounted(t *testing.T) {
	r := fixture(t)
	capture(t, r, "j1", "north", "", 30, "09:00", "09:45")
	rows := r.AccuracyByService()
	row, found := findAccuracy(rows, "")
	if !found {
		t.Fatalf("a captured call with no service type was dropped: %+v", rows)
	}
	if row.Jobs != 1 || row.MeanMin != 45 {
		t.Fatalf("row was %+v", row)
	}
	if !strings.Contains(row.Advice, "Give these a service type") {
		t.Fatalf("advice is %q", row.Advice)
	}
}

func TestCapturedJobsListsWorstOverrunFirst(t *testing.T) {
	r := fixture(t)
	capture(t, r, "small", "north", "ac-service", 60, "09:00", "10:05") // +5
	capture(t, r, "big", "north", "ac-service", 60, "11:00", "12:40")   // +40
	capture(t, r, "under", "north", "ac-service", 60, "13:00", "13:40") // -20
	rows := r.CapturedJobs()
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	if rows[0].JobID != "big" || rows[0].Over != 40 {
		t.Fatalf("first row is %+v", rows[0])
	}
	if rows[2].JobID != "under" || rows[2].Over != -20 {
		t.Fatalf("last row is %+v", rows[2])
	}
}

// A call that is still running has no duration and must not be averaged into
// anything.
func TestARunningCallHasNoDurationYet(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Service: "ac-service", Minutes: 60})
	if _, err := r.Start("j1", MustClock("09:00")); err != nil {
		t.Fatal(err)
	}
	if len(r.CapturedJobs()) != 0 {
		t.Fatal("a running call was counted as finished")
	}
	row, _ := findAccuracy(r.AccuracyByService(), "ac-service")
	if !row.Unknown {
		t.Fatal("a running call was averaged into the estimate check")
	}
}
