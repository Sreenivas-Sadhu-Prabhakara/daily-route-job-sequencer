package dispatch

import (
	"strings"
	"testing"
)

// A printed sheet outlives the screen that explained it, so the caveat and —
// far more important — the calls that could not be fitted have to be on the
// paper itself. A sheet that quietly omitted them would be the most dangerous
// thing this tool could produce.
func TestDayPlanCSVCarriesTheCaveatAndTheConflicts(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "a", Customer: "Anand", Phone: "9845000001", Zone: "north", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("12:00")})
	addJob(t, r, Job{ID: "b", Customer: "Bina", Phone: "9845000002", Zone: "south", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("11:00")})
	addJob(t, r, Job{ID: "out", Customer: "Hema", Zone: "far", Minutes: 30})
	if _, err := r.PutJob(Job{ID: "orphan", Customer: "Nobody's", Zone: "north", Minutes: 30}); err != nil {
		t.Fatal(err)
	}

	var sheet strings.Builder
	if err := WriteDayPlanCSV(&sheet, r, r.PlanDay(ClockUnset)); err != nil {
		t.Fatal(err)
	}
	text := sheet.String()

	for _, want := range []string{
		"not an optimal route",
		"no map",
		"Bina",
		"COULD NOT BE FITTED",
		"Anand",
		"ARE NOT ASSIGNED TO ANYBODY",
		"Nobody's",
		"TRAVEL ESTIMATE(S) ARE MISSING",
		"no travel estimate",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the sheet does not carry %q", want)
		}
	}
	if strings.Contains(text, "every job on the board was placed") {
		t.Error("a sheet with three unplaced calls claimed everything was placed")
	}
}

func TestDayPlanCSVSaysSoWhenEverythingFits(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "a", Customer: "Anand", Zone: "north", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("14:00")})
	var sheet strings.Builder
	if err := WriteDayPlanCSV(&sheet, r, r.PlanDay(ClockUnset)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sheet.String(), "every job on the board was placed") {
		t.Error("a clean sheet does not say it is clean")
	}
}

// A missing travel estimate must read as missing on paper too, never as a
// blank cell somebody takes for nought.
func TestMissingTravelIsSpeltOutOnThePaper(t *testing.T) {
	r := fixture(t)
	if _, err := r.PutZone(Zone{Code: "north", Name: "North ward", WithinMinutes: -1}); err != nil {
		t.Fatal(err)
	}
	addJob(t, r, Job{ID: "a", Customer: "Anand", Zone: "north", Minutes: 60})
	var sheet strings.Builder
	if err := WriteDayPlanCSV(&sheet, r, r.PlanDay(ClockUnset)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sheet.String(), "no within-zone estimate") {
		t.Errorf("sheet is:\n%s", sheet.String())
	}
}
