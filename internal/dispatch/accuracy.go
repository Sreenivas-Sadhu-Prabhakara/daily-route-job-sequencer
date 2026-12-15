package dispatch

import (
	"fmt"
	"sort"
)

// The start/stop times a technician captures are the only facts on this board,
// and their one real job beyond paying wages is to correct the dispatcher's own
// estimates. A tool that collects them and never shows them back is collecting
// them for nothing.
//
// Everything here is whole minutes. The mean is rounded half away from zero
// with integer arithmetic, so no average drifts by a fraction of a minute and
// no figure here was ever a binary float.

// Accuracy is how one service type's duration estimate has held up against the
// times actually captured.
type Accuracy struct {
	Service  string `json:"service"`
	Label    string `json:"label"`
	Estimate int    `json:"estimate"`
	// Jobs is how many finished calls this is based on. One call is not
	// evidence and the screen says so.
	Jobs     int `json:"jobs"`
	MeanMin  int `json:"meanMinutes"`
	Shortest int `json:"shortest"`
	Longest  int `json:"longest"`
	// Difference is mean minus estimate: positive means the work takes longer
	// than the estimate says.
	Difference int `json:"difference"`
	// Over is how many of those calls ran past the estimate.
	Over    int    `json:"over"`
	Advice  string `json:"advice"`
	Unknown bool   `json:"unknown"`
}

// roundedMean averages whole minutes, rounding half away from zero.
func roundedMean(total, count int) int {
	if count == 0 {
		return 0
	}
	if total >= 0 {
		return (2*total + count) / (2 * count)
	}
	return -((-2*total + count) / (2 * count))
}

// AccuracyByService compares every service type's estimate against the calls
// finished under it. A service type with no finished calls is reported with
// Unknown set — "no data yet" is a different statement from "the estimate is
// right", and this tool will not let the second be read off the first.
func (r *Register) AccuracyByService() []Accuracy {
	type bucket struct {
		count, total, over, shortest, longest int
	}
	buckets := map[string]*bucket{}

	for _, job := range r.Jobs {
		actual, known := job.ActualMinutes()
		if !known || job.Status == Cancelled {
			continue
		}
		key := job.Service
		b, found := buckets[key]
		if !found {
			b = &bucket{shortest: actual, longest: actual}
			buckets[key] = b
		}
		b.count++
		b.total += actual
		if actual > job.Minutes {
			b.over++
		}
		if actual < b.shortest {
			b.shortest = actual
		}
		if actual > b.longest {
			b.longest = actual
		}
	}

	out := []Accuracy{}
	seen := map[string]bool{}
	for _, service := range r.Services {
		seen[service.Key] = true
		row := Accuracy{Service: service.Key, Label: service.Label, Estimate: service.EstimateMinutes}
		b, found := buckets[service.Key]
		if !found || b.count == 0 {
			row.Unknown = true
			row.Advice = "No finished call has been captured under this service type yet, so there is nothing to check the estimate against."
			out = append(out, row)
			continue
		}
		row.Jobs = b.count
		row.MeanMin = roundedMean(b.total, b.count)
		row.Shortest = b.shortest
		row.Longest = b.longest
		row.Over = b.over
		row.Difference = row.MeanMin - row.Estimate
		row.Advice = adviceFor(row)
		out = append(out, row)
	}

	// Calls captured without a service type still happened, and their minutes
	// are still worth seeing.
	for key, b := range buckets {
		if seen[key] {
			continue
		}
		label := "Calls with no service type"
		if key != "" {
			label = fmt.Sprintf("Service type %q, which is no longer on the board", key)
		}
		row := Accuracy{
			Service: key, Label: label, Estimate: 0, Jobs: b.count,
			MeanMin: roundedMean(b.total, b.count), Shortest: b.shortest, Longest: b.longest, Over: b.over,
		}
		row.Advice = fmt.Sprintf("%d finished call(s) averaging %d min. Give these a service type and this tool can check an estimate against them.", b.count, row.MeanMin)
		out = append(out, row)
	}

	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Unknown != out[b].Unknown {
			return !out[a].Unknown
		}
		return out[a].Service < out[b].Service
	})
	return out
}

func adviceFor(row Accuracy) string {
	evidence := fmt.Sprintf("%d finished call(s), %d of them past the estimate, from %d to %d min",
		row.Jobs, row.Over, row.Shortest, row.Longest)
	thin := ""
	if row.Jobs < 5 {
		thin = " This is thin evidence — fewer than five calls."
	}
	switch {
	case row.Difference > 0:
		return fmt.Sprintf("Averaging %d min against your %d min estimate, %d min longer. Consider raising the estimate to %d min: %s.%s",
			row.MeanMin, row.Estimate, row.Difference, row.MeanMin, evidence, thin)
	case row.Difference < 0:
		return fmt.Sprintf("Averaging %d min against your %d min estimate, %d min shorter. The day has slack in it you could be selling: %s.%s",
			row.MeanMin, row.Estimate, -row.Difference, evidence, thin)
	default:
		return fmt.Sprintf("Averaging exactly your %d min estimate: %s.%s", row.Estimate, evidence, thin)
	}
}

// JobAccuracy is one finished call's estimate against what it actually took.
type JobAccuracy struct {
	JobID    string `json:"jobId"`
	Customer string `json:"customer"`
	Service  string `json:"service"`
	TechID   string `json:"techId"`
	Start    Clock  `json:"start"`
	End      Clock  `json:"end"`
	Estimate int    `json:"estimate"`
	Actual   int    `json:"actual"`
	Over     int    `json:"over"`
}

// CapturedJobs lists every call with both times captured, worst overrun first.
// These are the rows behind every average on the board.
func (r *Register) CapturedJobs() []JobAccuracy {
	out := []JobAccuracy{}
	for _, job := range r.Jobs {
		actual, known := job.ActualMinutes()
		if !known {
			continue
		}
		out = append(out, JobAccuracy{
			JobID: job.ID, Customer: job.Customer, Service: job.Service, TechID: job.TechID,
			Start: job.ActualStart, End: job.ActualEnd,
			Estimate: job.Minutes, Actual: actual, Over: actual - job.Minutes,
		})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Over > out[b].Over })
	return out
}
