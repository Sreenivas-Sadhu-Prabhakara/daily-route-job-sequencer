package dispatch

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTravelLookupKnowsWhereItsNumbersCameFrom(t *testing.T) {
	r := fixture(t)

	exact := r.TravelBetween("north", "south")
	if !exact.Known || exact.Minutes != 30 {
		t.Fatalf("exact lookup: %+v", exact)
	}
	if !strings.Contains(exact.Basis, "Meena") {
		t.Fatalf("an estimate should name whose it is: %q", exact.Basis)
	}

	reverse := r.TravelBetween("south", "north")
	if !reverse.Known || reverse.Minutes != 30 || !strings.Contains(reverse.Basis, "in reverse") {
		t.Fatalf("reverse lookup: %+v", reverse)
	}

	within := r.TravelBetween("east", "east")
	if !within.Known || within.Minutes != 10 || !strings.Contains(within.Basis, "within-zone") {
		t.Fatalf("within-zone lookup: %+v", within)
	}

	// An exact estimate must beat a reversed one, because traffic is not
	// symmetric and the dispatcher took the trouble to enter both.
	if _, err := r.PutTravel(TravelEstimate{From: "south", To: "north", Minutes: 45}); err != nil {
		t.Fatal(err)
	}
	if got := r.TravelBetween("south", "north"); got.Minutes != 45 || strings.Contains(got.Basis, "in reverse") {
		t.Fatalf("an exact estimate did not win: %+v", got)
	}

	unknown := r.TravelBetween("north", "nowhere")
	if unknown.Known || unknown.Minutes != 0 {
		t.Fatalf("an estimate appeared for a locality that does not exist: %+v", unknown)
	}
}

func TestZoneValidation(t *testing.T) {
	r := New()
	if _, err := r.PutZone(Zone{Code: "  ", Name: "nowhere"}); err == nil {
		t.Error("a zone with no code was accepted")
	}
	zone, err := r.PutZone(Zone{Code: "North Ward 12", WithinMinutes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if zone.Code != "north-ward-12" {
		t.Fatalf("code normalised to %q", zone.Code)
	}
	if zone.Name != "north-ward-12" {
		t.Fatalf("a nameless zone should fall back to its code, got %q", zone.Name)
	}
	if _, err := r.PutZone(Zone{Code: "x", WithinMinutes: 10000}); err == nil {
		t.Error("an absurd within-zone estimate was accepted")
	}
}

func TestTechnicianShiftValidation(t *testing.T) {
	r := fixture(t)
	cases := []struct {
		name string
		tech Technician
	}{
		{"no name", Technician{ID: "a", StartZone: "north", ShiftFrom: MustClock("09:00"), ShiftTo: MustClock("17:00")}},
		{"no shift", Technician{ID: "a", Name: "A", StartZone: "north"}},
		{"backwards shift", Technician{ID: "a", Name: "A", StartZone: "north", ShiftFrom: MustClock("17:00"), ShiftTo: MustClock("09:00")}},
		{"across midnight", Technician{ID: "a", Name: "A", StartZone: "north", ShiftFrom: MustClock("22:00"), ShiftTo: MustClock("06:00")}},
		{"unknown zone", Technician{ID: "a", Name: "A", StartZone: "atlantis", ShiftFrom: MustClock("09:00"), ShiftTo: MustClock("17:00")}},
	}
	for _, c := range cases {
		if _, err := r.PutTechnician(c.tech); err == nil {
			t.Errorf("%s was accepted", c.name)
		}
	}
}

func TestJobReferencesMustResolve(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutJob(Job{ID: "j1", Customer: "A", Zone: "atlantis", Minutes: 30}); err == nil {
		t.Error("a job in a locality nobody has described was accepted — it could never be sequenced")
	}
	if _, err := r.PutJob(Job{ID: "j1", Customer: "A", Zone: "north", Minutes: 30, TechID: "ghost"}); err == nil {
		t.Error("a job on a technician who is not on the board was accepted")
	}
	if _, err := r.PutJob(Job{ID: "j1", Customer: "A", Zone: "north", Minutes: 30, Service: "teleportation"}); err == nil {
		t.Error("a job with an unknown service type was accepted")
	}
	if _, err := r.PutJob(Job{ID: "j1", Zone: "north", Minutes: 30}); err == nil {
		t.Error("a job with no customer was accepted")
	}
	if _, err := r.PutJob(Job{ID: "j1", Customer: "A", Zone: "north", Minutes: 30,
		WindowFrom: MustClock("10:00")}); err == nil {
		t.Error("half a window was accepted")
	}

	// A service type fills in the duration when the form leaves it blank.
	job, err := r.PutJob(Job{ID: "j1", Customer: "A", Zone: "north", Service: "ac-service"})
	if err != nil {
		t.Fatal(err)
	}
	if job.Minutes != 60 {
		t.Fatalf("the service estimate was not applied, got %d min", job.Minutes)
	}
}

func TestStartAndStopCaptureIsOneShot(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Minutes: 60})

	if _, err := r.Stop("j1", MustClock("10:00")); err == nil {
		t.Error("a job was stopped before it was started")
	}
	if _, err := r.Start("j1", MustClock("09:05")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start("j1", MustClock("09:40")); err == nil {
		t.Error("a second tap on start overwrote a captured time")
	}
	if _, err := r.Stop("j1", MustClock("09:00")); err == nil {
		t.Error("a job finished before it started")
	}
	job, err := r.Stop("j1", MustClock("10:25"))
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != Done {
		t.Fatalf("status is %q", job.Status)
	}
	actual, known := job.ActualMinutes()
	if !known || actual != 80 {
		t.Fatalf("captured duration %d (known %v)", actual, known)
	}
	if _, err := r.Stop("j1", MustClock("11:00")); err == nil {
		t.Error("a finished job was finished again")
	}
	if _, err := r.SetStatus("j1", Planned); err == nil {
		t.Error("a job with a captured start went back to planned")
	}
	if _, err := r.SetStatus("j1", Done); err == nil {
		t.Error("a job was marked done without capturing a time")
	}
}

// An edit to a job must not wipe the only facts on the board.
func TestEditingAJobKeepsItsCapturedTimes(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Minutes: 60})
	if _, err := r.Start("j1", MustClock("09:05")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stop("j1", MustClock("10:25")); err != nil {
		t.Fatal(err)
	}
	saved, err := r.PutJob(Job{ID: "j1", Customer: "Renamed", Zone: "north", Minutes: 75, TechID: "ravi", Status: Done})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ActualStart != MustClock("09:05") || saved.ActualEnd != MustClock("10:25") {
		t.Fatalf("captured times were lost: %s to %s", saved.ActualStart, saved.ActualEnd)
	}
}

func TestAssignRefusesToMoveWorkInProgress(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Minutes: 60})
	if _, err := r.Start("j1", MustClock("09:05")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Assign("j1", "", 0); err == nil {
		t.Error("a job somebody is doing was unassigned")
	}
}

func TestRemovingAZoneInUseIsRefused(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Customer: "A", Zone: "south", Minutes: 30})
	if err := r.RemoveZone("south"); err == nil {
		t.Error("a locality with work in it was deleted")
	}
	if err := r.RemoveZone("north"); err == nil {
		t.Error("a locality a technician starts in was deleted")
	}
	if err := r.RemoveZone("east"); err != nil {
		t.Fatal(err)
	}
	// Its travel estimates go with it rather than dangling.
	for _, estimate := range r.Travel {
		if estimate.From == "east" || estimate.To == "east" {
			t.Fatalf("an estimate for a deleted locality survived: %+v", estimate)
		}
	}
	if err := r.RemoveZone("east"); err == nil {
		t.Error("deleting a locality twice was not reported")
	}
}

// Removing a technician must not delete the work: those customers are still
// expecting somebody.
func TestRemovingATechnicianKeepsTheWork(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Minutes: 30})
	count, err := r.RemoveTechnician("ravi")
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("%d jobs unassigned", count)
	}
	job, found := r.Job("j1")
	if !found || job.TechID != "" {
		t.Fatalf("job is %+v", job)
	}
}

func TestRoundTripThroughJSONKeepsUnsetTimesUnset(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Zone: "north", Minutes: 30})
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	back := New()
	if err := json.Unmarshal(raw, back); err != nil {
		t.Fatal(err)
	}
	back.Normalise()
	job, found := back.Job("j1")
	if !found {
		t.Fatal("the job did not survive the round trip")
	}
	if job.ActualStart.Set() || job.WindowFrom.Set() || job.PromisedFrom.Set() {
		t.Fatalf("times nobody gave came back set: %+v", job)
	}
	if got := back.TravelBetween("north", "south"); !got.Known || got.Minutes != 30 {
		t.Fatalf("travel estimate after round trip: %+v", got)
	}
}
