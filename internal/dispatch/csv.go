package dispatch

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// WriteDayPlanCSV writes the day's sequence as a sheet a dispatcher can print
// or hand to a technician.
//
// Two things ride along with the rows on purpose. The caveat is written into
// the file itself, because a printed sheet outlives the screen that explained
// it. And the conflicts are written underneath, because a sheet that silently
// omitted the three calls that could not be fitted would be the most dangerous
// piece of paper this tool could produce.
//
// The file holds customer names, addresses and phone numbers. It is personal
// data: it belongs on the dispatcher's own machine and goes no further.
func WriteDayPlanCSV(w io.Writer, r *Register, day Day) error {
	out := csv.NewWriter(w)
	defer out.Flush()

	rows := [][]string{
		{"# Daily route and job sequencer — suggested order, not an optimal route"},
		{"# " + Caveat},
		{"# rule used: " + MethodName},
		{"# day", day.Day.String(), "planned from", day.PlanFrom.String()},
		{},
		{"technician", "position", "job", "customer", "phone", "locality", "address",
			"travel min", "travel estimate from", "arrive", "waits min", "start", "finish",
			"planned min", "window from", "window to", "captured", "status", "why"},
	}
	for _, plan := range day.Plans {
		for _, place := range plan.Placements {
			captured := "estimate"
			if place.Captured {
				captured = "CAPTURED"
			}
			rows = append(rows, []string{
				plan.TechName,
				strconv.Itoa(place.Position),
				place.JobID,
				place.Customer,
				place.Phone,
				place.ZoneName,
				place.Address,
				travelCell(place.Travel),
				place.Travel.Basis,
				place.ArriveAt.String(),
				strconv.Itoa(place.WaitMinutes),
				place.StartAt.String(),
				place.EndAt.String(),
				strconv.Itoa(place.Minutes),
				place.WindowFrom.String(),
				place.WindowTo.String(),
				captured,
				string(place.Status),
				strings.Join(place.Why, " · "),
			})
		}
	}
	for _, row := range rows {
		if err := out.Write(row); err != nil {
			return err
		}
	}

	conflicts := [][]string{}
	for _, plan := range day.Plans {
		for _, clash := range plan.Conflicts {
			conflicts = append(conflicts, []string{
				plan.TechName, clash.JobID, clash.Customer, clash.ZoneName, clash.Kind, clash.Detail, clash.After,
			})
		}
	}
	tail := [][]string{{}}
	if len(conflicts) == 0 && len(day.Unassigned) == 0 {
		tail = append(tail, []string{"# every job on the board was placed in a plan"})
	}
	if len(conflicts) > 0 {
		tail = append(tail, []string{fmt.Sprintf("# %d CALL(S) COULD NOT BE FITTED — these promises are not kept by this plan", len(conflicts))})
		tail = append(tail, []string{"technician", "job", "customer", "locality", "problem", "detail", "blocked behind"})
		tail = append(tail, conflicts...)
	}
	if len(day.Unassigned) > 0 {
		tail = append(tail, []string{})
		tail = append(tail, []string{fmt.Sprintf("# %d CALL(S) ARE NOT ASSIGNED TO ANYBODY", len(day.Unassigned))})
		tail = append(tail, []string{"job", "customer", "locality", "window from", "window to", "planned min"})
		for _, job := range day.Unassigned {
			tail = append(tail, []string{
				job.ID, job.Customer, r.ZoneName(job.Zone),
				job.WindowFrom.String(), job.WindowTo.String(), strconv.Itoa(job.Minutes),
			})
		}
	}
	if len(day.MissingTravel) > 0 {
		tail = append(tail, []string{})
		tail = append(tail, []string{fmt.Sprintf("# %d TRAVEL ESTIMATE(S) ARE MISSING — no figure was assumed for these", len(day.MissingTravel))})
		tail = append(tail, []string{"from", "to", "problem"})
		for _, leg := range day.MissingTravel {
			tail = append(tail, []string{r.ZoneName(leg.From), r.ZoneName(leg.To), leg.Basis})
		}
	}
	for _, row := range tail {
		if err := out.Write(row); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func travelCell(leg TravelLeg) string {
	if !leg.Known {
		return "NO ESTIMATE"
	}
	return strconv.Itoa(leg.Minutes)
}
