package dispatch

import (
	"strings"
	"testing"
	"time"
)

// fixture is one small service firm: four localities, one technician on a nine
// to five, and travel estimates the dispatcher entered for some pairs and not
// others. "far" deliberately has no estimate to anywhere, because a locality
// nobody has estimated is the case this tool has to get right.
func fixture(t *testing.T) *Register {
	t.Helper()
	r := New()
	r.Day = NewDate(2026, time.December, 15)
	r.Settings.Firm = "Sunrise Cooling"

	for _, zone := range []Zone{
		{Code: "north", Name: "North ward", WithinMinutes: 10},
		{Code: "south", Name: "South ward", WithinMinutes: 15},
		{Code: "east", Name: "East ward", WithinMinutes: 10},
		{Code: "far", Name: "Outer village", WithinMinutes: 20},
	} {
		if _, err := r.PutZone(zone); err != nil {
			t.Fatalf("zone %s: %v", zone.Code, err)
		}
	}
	// Only one direction is entered for north/south on purpose: the reverse
	// has to be reported as a reversed estimate, not invented.
	for _, estimate := range []TravelEstimate{
		{From: "north", To: "south", Minutes: 30, SetBy: "Meena"},
		{From: "north", To: "east", Minutes: 20, SetBy: "Meena"},
		{From: "south", To: "east", Minutes: 25, SetBy: "Meena"},
		{From: "east", To: "south", Minutes: 25, SetBy: "Meena"},
	} {
		if _, err := r.PutTravel(estimate); err != nil {
			t.Fatalf("travel %s→%s: %v", estimate.From, estimate.To, err)
		}
	}
	if _, err := r.PutService(ServiceType{Key: "ac-service", Label: "AC service", EstimateMinutes: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PutTechnician(Technician{
		ID: "ravi", Name: "Ravi", Phone: "9000000001", StartZone: "north",
		ShiftFrom: MustClock("09:00"), ShiftTo: MustClock("17:00"), Active: true,
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

func addJob(t *testing.T, r *Register, job Job) {
	t.Helper()
	if job.TechID == "" {
		job.TechID = "ravi"
	}
	if job.Customer == "" {
		job.Customer = "Customer " + job.ID
	}
	if _, err := r.PutJob(job); err != nil {
		t.Fatalf("job %s: %v", job.ID, err)
	}
}

func placementIDs(plan Plan) []string {
	out := []string{}
	for _, place := range plan.Placements {
		out = append(out, place.JobID)
	}
	return out
}

func findConflict(plan Plan, jobID string) (Conflict, bool) {
	for _, clash := range plan.Conflicts {
		if clash.JobID == jobID {
			return clash, true
		}
	}
	return Conflict{}, false
}

// The order is the tightest window first, and every placement says why it is
// where it is. A sequence a dispatcher cannot interrogate is one they stop
// thinking about.
func TestSequenceTakesTheTightestWindowFirstAndShowsItsWorking(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "a", Zone: "north", Service: "ac-service", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("14:00")})
	addJob(t, r, Job{ID: "b", Zone: "south", Service: "ac-service", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("11:00")})

	plan := r.PlanFor("ravi", ClockUnset)
	if !plan.Feasible() {
		t.Fatalf("both calls should fit: %+v", plan.Conflicts)
	}
	if got := placementIDs(plan); len(got) != 2 || got[0] != "b" || got[1] != "a" {
		t.Fatalf("order was %v, want [b a] — b's window closes first", got)
	}

	first := plan.Placements[0]
	if first.ArriveAt != MustClock("09:30") || first.EndAt != MustClock("10:30") {
		t.Fatalf("first call: arrive %s, finish %s", first.ArriveAt, first.EndAt)
	}
	if len(first.Why) == 0 || !strings.Contains(strings.Join(first.Why, " "), "09:00 to 11:00") {
		t.Fatalf("the first placement does not explain itself: %v", first.Why)
	}

	// 10:30 finish, 10 min wrap-up, 30 min back north = 11:10.
	second := plan.Placements[1]
	if second.ArriveAt != MustClock("11:10") {
		t.Fatalf("second call arrives %s, want 11:10", second.ArriveAt)
	}
	if !strings.Contains(second.Travel.Basis, "used in reverse") {
		t.Fatalf("a reversed estimate must say so, got %q", second.Travel.Basis)
	}
	if plan.TravelMinutes != 60 || plan.WorkMinutes != 120 {
		t.Fatalf("totals: %d travel, %d work", plan.TravelMinutes, plan.WorkMinutes)
	}
	if strings.Contains(strings.ToLower(plan.Method), "optimal") {
		t.Fatalf("the rule must not be sold as optimal: %q", plan.Method)
	}
	if !strings.Contains(plan.Caveat, "not an optimal route") || !strings.Contains(plan.Caveat, "no map") {
		t.Fatalf("the caveat must disclaim both optimality and a map: %q", plan.Caveat)
	}
}

// Two overlapping windows in two different localities: one of the promises
// cannot be kept, and the tool has to say which and what blocked it.
func TestOverlappingWindowsInDifferentZonesFailLoudly(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "a", Customer: "Anand", Zone: "north", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("12:00")})
	addJob(t, r, Job{ID: "b", Customer: "Bina", Zone: "south", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("11:00")})

	plan := r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 1 || plan.Placements[0].JobID != "b" {
		t.Fatalf("placements were %v", placementIDs(plan))
	}
	if len(plan.Conflicts) != 1 {
		t.Fatalf("expected exactly one named conflict, got %+v", plan.Conflicts)
	}
	clash := plan.Conflicts[0]
	if clash.JobID != "a" || clash.Kind != ConflictWindowMissed {
		t.Fatalf("conflict was %+v", clash)
	}
	if clash.After != "b" || clash.AfterCustomer != "Bina" {
		t.Fatalf("a conflict must name the call that squeezed it out, got after=%q/%q", clash.After, clash.AfterCustomer)
	}
	for _, want := range []string{"11:10", "11:00", "09:00", "12:00"} {
		if !strings.Contains(clash.Detail, want) {
			t.Fatalf("conflict detail %q does not mention %q", clash.Detail, want)
		}
	}
}

// A window that closed before the plan even starts is a promise already broken.
// It must never be quietly rescheduled into the afternoon.
func TestWindowAlreadyPastIsReportedNotRescheduled(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "late", Customer: "Dev", Zone: "north", Minutes: 30,
		WindowFrom: MustClock("08:00"), WindowTo: MustClock("09:30")})

	plan := r.PlanFor("ravi", MustClock("10:00"))
	if len(plan.Placements) != 0 {
		t.Fatalf("a closed window was scheduled anyway: %v", placementIDs(plan))
	}
	clash, found := findConflict(plan, "late")
	if !found || clash.Kind != ConflictWindowPast {
		t.Fatalf("conflict was %+v", plan.Conflicts)
	}
	if !strings.Contains(clash.Detail, "09:30") || !strings.Contains(clash.Detail, "10:00") {
		t.Fatalf("detail %q should name the closed window and the current time", clash.Detail)
	}
	if !strings.Contains(strings.ToLower(clash.Detail), "ring them") {
		t.Fatalf("detail %q should tell the dispatcher to ring the customer", clash.Detail)
	}
}

// A job that needs longer than the window agreed for it cannot be kept however
// the day is ordered, and saying so early is the only honest answer.
func TestJobLongerThanItsOwnWindow(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "big", Customer: "Esha", Zone: "north", Minutes: 90,
		WindowFrom: MustClock("10:00"), WindowTo: MustClock("11:00")})

	plan := r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 0 {
		t.Fatalf("an impossible window was scheduled: %v", placementIDs(plan))
	}
	clash, found := findConflict(plan, "big")
	if !found || clash.Kind != ConflictWindowTooShort {
		t.Fatalf("conflict was %+v", plan.Conflicts)
	}
	for _, want := range []string{"90", "10:00", "11:00", "60"} {
		if !strings.Contains(clash.Detail, want) {
			t.Fatalf("detail %q does not mention %q", clash.Detail, want)
		}
	}
}

// A shift with no room left says so, names the shift end, and does not run a
// technician past it.
func TestTechnicianWithNoCapacityLeft(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "x", Customer: "Farid", Zone: "north", Minutes: 300})
	addJob(t, r, Job{ID: "y", Customer: "Gita", Zone: "north", Minutes: 300})

	plan := r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 1 || plan.Placements[0].JobID != "x" {
		t.Fatalf("placements were %v", placementIDs(plan))
	}
	if plan.Placements[0].EndAt != MustClock("14:10") {
		t.Fatalf("first call finishes %s, want 14:10", plan.Placements[0].EndAt)
	}
	clash, found := findConflict(plan, "y")
	if !found || clash.Kind != ConflictNoCapacity {
		t.Fatalf("conflict was %+v", plan.Conflicts)
	}
	for _, want := range []string{"Ravi", "17:00", "19:30"} {
		if !strings.Contains(clash.Detail, want) {
			t.Fatalf("detail %q does not mention %q", clash.Detail, want)
		}
	}
}

// The one that must never be papered over: a locality with no travel estimate
// is reported as having no estimate. It is never treated as a short drive and
// never as nought minutes.
func TestZoneWithNoTravelEstimateIsNeverAssumedZero(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "out", Customer: "Hema", Zone: "far", Minutes: 45,
		WindowFrom: MustClock("10:00"), WindowTo: MustClock("16:00")})

	leg := r.TravelBetween("north", "far")
	if leg.Known {
		t.Fatal("an estimate appeared from nowhere")
	}
	if leg.Minutes != 0 || !strings.Contains(leg.Basis, "no travel estimate") {
		t.Fatalf("leg was %+v — a missing estimate must say so", leg)
	}

	plan := r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 0 {
		t.Fatalf("a call with no travel estimate was scheduled anyway: %v", placementIDs(plan))
	}
	clash, found := findConflict(plan, "out")
	if !found || clash.Kind != ConflictNoTravelEstimate {
		t.Fatalf("conflict was %+v", plan.Conflicts)
	}
	if !strings.Contains(clash.Detail, "no travel estimate") {
		t.Fatalf("detail %q must say there is no estimate", clash.Detail)
	}
	if !strings.Contains(strings.ToLower(clash.Detail), "will not guess") {
		t.Fatalf("detail %q should say the tool will not guess", clash.Detail)
	}

	missing := r.MissingTravel()
	foundPair := false
	for _, pair := range missing {
		if pair.From == "north" && pair.To == "far" {
			foundPair = true
		}
	}
	if !foundPair {
		t.Fatalf("the missing pair is not listed for the dispatcher to fill in: %+v", missing)
	}

	// And once the dispatcher supplies the figure, the same call schedules.
	if _, err := r.PutTravel(TravelEstimate{From: "north", To: "far", Minutes: 50, SetBy: "Meena"}); err != nil {
		t.Fatal(err)
	}
	plan = r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 1 || !plan.Feasible() {
		t.Fatalf("with the estimate entered the call should fit: %+v", plan)
	}
	if plan.Placements[0].ArriveAt != MustClock("09:50") {
		t.Fatalf("arrives %s, want 09:50", plan.Placements[0].ArriveAt)
	}
}

// A within-zone estimate nobody has given is the same failure in miniature: a
// hop inside a locality is not free either.
func TestZoneWithNoWithinEstimateIsNeverAssumedZero(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutZone(Zone{Code: "north", Name: "North ward", WithinMinutes: -1}); err != nil {
		t.Fatal(err)
	}
	leg := r.TravelBetween("north", "north")
	if leg.Known || leg.Minutes != 0 {
		t.Fatalf("leg was %+v", leg)
	}
	if !strings.Contains(leg.Basis, "no within-zone estimate") {
		t.Fatalf("basis was %q", leg.Basis)
	}
}

// The dispatcher's own order wins, and when their order cannot be kept the
// tool reports that rather than quietly shuffling it.
func TestHandPlacedOrderIsHonouredAndNeverSilentlyReordered(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "a", Zone: "north", Minutes: 60, Pin: 2})
	addJob(t, r, Job{ID: "b", Zone: "south", Minutes: 60, Pin: 1,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("16:00")})
	addJob(t, r, Job{ID: "c", Zone: "east", Minutes: 30})

	plan := r.PlanFor("ravi", ClockUnset)
	got := placementIDs(plan)
	if len(got) != 3 || got[0] != "b" || got[1] != "a" {
		t.Fatalf("hand-placed order ignored: %v", got)
	}
	if !plan.Placements[0].Pinned || !strings.Contains(strings.Join(plan.Placements[0].Why, " "), "by hand") {
		t.Fatalf("a pinned placement must say it was pinned: %+v", plan.Placements[0])
	}
	if plan.Placements[2].Pinned {
		t.Fatal("an unpinned call was reported as pinned")
	}

	// Pin a call this tool cannot reach to the front: nothing is reordered
	// around it, and the reason is named.
	addJob(t, r, Job{ID: "out", Zone: "far", Minutes: 30, Pin: 1})
	if _, err := r.Assign("b", "ravi", 2); err != nil {
		t.Fatal(err)
	}
	plan = r.PlanFor("ravi", ClockUnset)
	if len(plan.Placements) != 0 {
		t.Fatalf("the tool worked around a hand-placed call it could not keep: %v", placementIDs(plan))
	}
	clash, found := findConflict(plan, "out")
	if !found || clash.Kind != ConflictNoTravelEstimate {
		t.Fatalf("conflicts were %+v", plan.Conflicts)
	}
	if len(plan.Conflicts) != 4 {
		t.Fatalf("every unplaced call must be reported, got %d", len(plan.Conflicts))
	}
}

// A call that overran is a fact, and every arrival behind it moves. The plan
// must show the new times, not the ones from eight in the morning.
func TestAnOverrunMovesEveryArrivalBehindIt(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "b", Customer: "Bina", Zone: "south", Service: "ac-service", Minutes: 60})
	addJob(t, r, Job{ID: "a", Customer: "Anand", Zone: "north", Minutes: 60})
	if _, err := r.Start("b", MustClock("09:30")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stop("b", MustClock("11:05")); err != nil {
		t.Fatal(err)
	}

	plan := r.PlanFor("ravi", MustClock("11:05"))
	if len(plan.Placements) != 2 {
		t.Fatalf("placements %v, conflicts %+v", placementIDs(plan), plan.Conflicts)
	}
	done := plan.Placements[0]
	if !done.Captured || done.StartAt != MustClock("09:30") || done.EndAt != MustClock("11:05") {
		t.Fatalf("the captured call is wrong: %+v", done)
	}
	if done.ArriveAt.Set() {
		t.Fatalf("an arrival nobody recorded was reported as %s", done.ArriveAt)
	}
	if len(plan.Overruns) != 1 || plan.Overruns[0].Over != 35 {
		t.Fatalf("overruns were %+v", plan.Overruns)
	}
	if !strings.Contains(strings.Join(done.Warnings, " "), "35 min longer") {
		t.Fatalf("the overrun is not surfaced: %v", done.Warnings)
	}
	// 11:05 finish, 10 min wrap-up, 30 min south→north in reverse = 11:45.
	if plan.Placements[1].ArriveAt != MustClock("11:45") {
		t.Fatalf("the next call arrives %s, want 11:45", plan.Placements[1].ArriveAt)
	}
	if plan.Placements[1].Captured {
		t.Fatal("an estimated arrival was marked as captured")
	}
}

// An empty plan is not an all-clear. Work nobody has been given has to come
// back as work nobody has been given.
func TestUnassignedWorkIsNotSilence(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutJob(Job{ID: "orphan", Customer: "Nobody's", Zone: "north", Minutes: 30}); err != nil {
		t.Fatal(err)
	}
	day := r.PlanDay(ClockUnset)
	if len(day.Plans) != 1 || len(day.Plans[0].Placements) != 0 {
		t.Fatalf("plans were %+v", day.Plans)
	}
	if len(day.Unassigned) != 1 || day.Unassigned[0].ID != "orphan" {
		t.Fatalf("unassigned work vanished: %+v", day.Unassigned)
	}
	if day.Placed != 0 || day.Conflicts != 0 {
		t.Fatalf("counts were placed=%d conflicts=%d", day.Placed, day.Conflicts)
	}
	if day.Caveat == "" || day.Method == "" {
		t.Fatal("the day carries no caveat")
	}
}

// Waiting at a kerbside for a window to open is time, and the plan says so
// rather than hiding it inside a travel figure.
func TestWaitingForAWindowIsShown(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "late-window", Zone: "north", Minutes: 30,
		WindowFrom: MustClock("11:00"), WindowTo: MustClock("12:00")})
	plan := r.PlanFor("ravi", ClockUnset)
	place := plan.Placements[0]
	if place.ArriveAt != MustClock("09:10") || place.StartAt != MustClock("11:00") {
		t.Fatalf("arrive %s start %s", place.ArriveAt, place.StartAt)
	}
	if place.WaitMinutes != 110 || plan.IdleMinutes != 110 {
		t.Fatalf("wait was %d, plan idle %d", place.WaitMinutes, plan.IdleMinutes)
	}
	if !strings.Contains(strings.Join(place.Warnings, " "), "waits 110 min") {
		t.Fatalf("the wait is not warned about: %v", place.Warnings)
	}
}
