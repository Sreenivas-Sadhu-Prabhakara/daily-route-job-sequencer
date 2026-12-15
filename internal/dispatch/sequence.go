package dispatch

import (
	"fmt"
	"sort"
)

// MethodName names the rule this tool actually uses, in the words a dispatcher
// would use. It is deliberately not the word "optimal".
//
// Sequencing calls across a city with promised arrival windows is the vehicle
// routing problem with time windows. It is NP-hard: nobody computes the true
// best order for twenty calls on a laptop in a morning, and a tool that claimed
// to would be lying. What this does instead is the rule a good dispatcher uses
// on paper — go to the call whose window closes first, and prefer one that is
// already in the locality you are standing in — and then it shows its working
// so the person holding the phone can disagree with it.
const MethodName = "whichever call's window closes first, nearest locality breaking the tie"

// Caveat is the standing warning that travels with every plan this tool
// produces, into the API, the screen and the printed sheet. It is not
// decoration: the numbers underneath it are a person's guesses about their own
// city, and a reader who forgets that will trust a sequence further than it
// deserves.
const Caveat = "A suggested order, not an optimal route. Every travel time here is an estimate the dispatcher typed in for a pair of localities; this tool has no map, no address lookup and no network connection, so it has not measured a single drive. Reorder anything that looks wrong to the person who knows the roads."

// Conflict kinds. Each one is a different thing going wrong and each one is
// reported in its own words, because "could not schedule" tells a dispatcher
// nothing they can act on.
const (
	// ConflictNoTravelEstimate is the one that must never be papered over.
	// A missing estimate is not a short drive.
	ConflictNoTravelEstimate = "no-travel-estimate"
	// ConflictWindowPast is a promise whose window has already closed.
	ConflictWindowPast = "window-past"
	// ConflictWindowTooShort is a job that cannot fit in its own window
	// however the day is ordered.
	ConflictWindowTooShort = "window-too-short"
	// ConflictWindowMissed is a window that cannot be met given the calls
	// already ahead of it.
	ConflictWindowMissed = "window-missed"
	// ConflictNoCapacity is a shift with no room left.
	ConflictNoCapacity = "no-capacity"
	// ConflictNoZone is a job pointing at a locality that is not on the board.
	ConflictNoZone = "no-zone"
)

// Placement is one call in a suggested sequence, with everything needed to
// argue with it.
type Placement struct {
	Position int    `json:"position"`
	JobID    string `json:"jobId"`
	Customer string `json:"customer"`
	Phone    string `json:"phone"`
	Address  string `json:"address"`
	Zone     string `json:"zone"`
	ZoneName string `json:"zoneName"`
	Service  string `json:"service"`
	Pinned   bool   `json:"pinned"`

	Travel TravelLeg `json:"travel"`

	LeaveAt     Clock `json:"leaveAt"`
	ArriveAt    Clock `json:"arriveAt"`
	WaitMinutes int   `json:"waitMinutes"`
	StartAt     Clock `json:"startAt"`
	EndAt       Clock `json:"endAt"`
	Minutes     int   `json:"minutes"`
	SlackBefore int   `json:"slackBefore"`

	WindowFrom Clock `json:"windowFrom"`
	WindowTo   Clock `json:"windowTo"`

	// Captured is true when StartAt and EndAt are recorded facts rather than
	// this tool's arithmetic. The screen must not render the two the same way.
	Captured bool   `json:"captured"`
	Status   Status `json:"status"`

	// Why is the reasoning for this call being here rather than somewhere
	// else, in order. A sequence a dispatcher cannot interrogate is a sequence
	// they will stop thinking about.
	Why      []string `json:"why"`
	Warnings []string `json:"warnings"`
}

// Conflict is a job that could not be placed, named along with what it clashed
// with. A plan that drops a job without saying so has broken a promise to a
// customer on the dispatcher's behalf.
type Conflict struct {
	JobID    string `json:"jobId"`
	Customer string `json:"customer"`
	Zone     string `json:"zone"`
	ZoneName string `json:"zoneName"`
	Kind     string `json:"kind"`
	Detail   string `json:"detail"`
	// After names the call that squeezed this one out, where there is one.
	After         string `json:"after"`
	AfterCustomer string `json:"afterCustomer"`
}

// Overrun is a finished call that took longer, or less time, than the estimate
// it was planned on. These are the facts that move every later arrival, and
// they are the figures the dispatcher should correct their own estimates with.
type Overrun struct {
	JobID     string `json:"jobId"`
	Customer  string `json:"customer"`
	Service   string `json:"service"`
	Estimated int    `json:"estimated"`
	Actual    int    `json:"actual"`
	Over      int    `json:"over"`
}

// Plan is one technician's day.
type Plan struct {
	TechID    string `json:"techId"`
	TechName  string `json:"techName"`
	StartZone string `json:"startZone"`
	ZoneName  string `json:"zoneName"`
	ShiftFrom Clock  `json:"shiftFrom"`
	ShiftTo   Clock  `json:"shiftTo"`
	// PlanFrom is the clock this plan was worked out from: now, or the start
	// of the shift when the day has not begun.
	PlanFrom Clock `json:"planFrom"`

	Placements []Placement `json:"placements"`
	Conflicts  []Conflict  `json:"conflicts"`
	Overruns   []Overrun   `json:"overruns"`

	// FinishAt is the estimated end of the last call, and IdleMinutes the time
	// spent waiting at kerbsides for windows to open.
	FinishAt      Clock `json:"finishAt"`
	IdleMinutes   int   `json:"idleMinutes"`
	TravelMinutes int   `json:"travelMinutes"`
	WorkMinutes   int   `json:"workMinutes"`

	Method string `json:"method"`
	Caveat string `json:"caveat"`
}

// Feasible reports whether every job assigned to this technician found a place.
func (p Plan) Feasible() bool { return len(p.Conflicts) == 0 }

// PlanFor works out one technician's suggested sequence.
//
// from is the clock to plan from — normally now, so that a plan drawn at
// eleven does not pretend the morning is still available. Pass ClockUnset to
// plan the whole shift from its start, which is what the dispatcher wants the
// night before.
func (r *Register) PlanFor(techID string, from Clock) Plan {
	tech, found := r.Technician(techID)
	plan := Plan{
		TechID:     techID,
		TechName:   tech.Name,
		StartZone:  tech.StartZone,
		ZoneName:   r.ZoneName(tech.StartZone),
		ShiftFrom:  tech.ShiftFrom,
		ShiftTo:    tech.ShiftTo,
		Placements: []Placement{},
		Conflicts:  []Conflict{},
		Overruns:   []Overrun{},
		Method:     MethodName,
		Caveat:     Caveat,
	}
	if !found {
		plan.TechName = techID
		return plan
	}

	cursor := tech.ShiftFrom
	if from.Set() && from.Later(cursor) {
		cursor = from
	}
	plan.PlanFrom = cursor
	atZone := tech.StartZone

	jobs := r.JobsFor(techID)

	// 1. What has actually happened comes first and is not negotiable. These
	//    placements carry captured times, and when one of them overran, every
	//    arrival after it moves — which is exactly what the dispatcher needs
	//    to see rather than a stale plan from eight in the morning.
	captured := []Job{}
	pending := []Job{}
	for _, job := range jobs {
		switch {
		case job.Status == Cancelled:
			continue
		case job.ActualStart.Set():
			captured = append(captured, job)
		default:
			pending = append(pending, job)
		}
	}
	sort.SliceStable(captured, func(a, b int) bool { return captured[a].ActualStart < captured[b].ActualStart })

	position := 0
	for _, job := range captured {
		position++
		leg := r.TravelBetween(atZone, job.Zone)
		place := r.placement(job, position, leg)
		place.Captured = true
		place.StartAt = job.ActualStart
		// Only the start and the stop are captured. Nobody records the moment
		// the van pulled up, so this tool does not report one: an arrival
		// drawn as a fact that was never recorded is exactly the confusion
		// between measurement and arithmetic this file exists to avoid.
		place.ArriveAt = ClockUnset
		place.LeaveAt = ClockUnset
		if actual, known := job.ActualMinutes(); known {
			place.EndAt = job.ActualEnd
			place.Why = append(place.Why, fmt.Sprintf("recorded: started %s, finished %s (%d min)", job.ActualStart, job.ActualEnd, actual))
			if actual != job.Minutes {
				over := actual - job.Minutes
				word := "longer than"
				if over < 0 {
					word = "less than"
					over = -over
				}
				place.Warnings = append(place.Warnings, fmt.Sprintf("took %d min %s the %d min it was planned on — every call after it moves", over, word, job.Minutes))
				plan.Overruns = append(plan.Overruns, Overrun{
					JobID: job.ID, Customer: job.Customer, Service: job.Service,
					Estimated: job.Minutes, Actual: actual, Over: actual - job.Minutes,
				})
			}
			cursor = job.ActualEnd
			plan.WorkMinutes += actual
		} else {
			place.EndAt = job.ActualStart.Plus(job.Minutes)
			place.Why = append(place.Why, fmt.Sprintf("in progress: started %s, and this tool is assuming your %d min estimate for the rest of it", job.ActualStart, job.Minutes))
			place.Warnings = append(place.Warnings, "still running — the finish time below is an estimate, not a record")
			cursor = place.EndAt
			plan.WorkMinutes += job.Minutes
		}
		if from.Set() && from.Later(cursor) {
			cursor = from
		}
		atZone = job.Zone
		plan.Placements = append(plan.Placements, place)
	}

	// 2. Jobs whose own window cannot hold them, or whose window has already
	//    closed, are conflicts before any ordering happens: no sequence saves
	//    them and pretending otherwise would hide a promise already broken.
	queue := []Job{}
	for _, job := range pending {
		if _, known := r.Zone(job.Zone); !known {
			plan.Conflicts = append(plan.Conflicts, r.conflict(job, ConflictNoZone,
				fmt.Sprintf("locality %q is not on the board, so this tool has no travel estimate for it at all", job.Zone), ""))
			continue
		}
		if job.WindowFrom.Set() {
			width := int(job.WindowTo - job.WindowFrom)
			if job.Minutes > width {
				plan.Conflicts = append(plan.Conflicts, r.conflict(job, ConflictWindowTooShort,
					fmt.Sprintf("the call is planned at %d min but the window agreed with the customer, %s to %s, is only %d min wide — it cannot be kept however the day is ordered", job.Minutes, job.WindowFrom, job.WindowTo, width), ""))
				continue
			}
			if !job.WindowTo.Later(cursor) {
				plan.Conflicts = append(plan.Conflicts, r.conflict(job, ConflictWindowPast,
					fmt.Sprintf("the window agreed with the customer closed at %s and the first free moment on this plan is %s — the promise is already broken, ring them", job.WindowTo, cursor), ""))
				continue
			}
		}
		queue = append(queue, job)
	}

	// 3. The dispatcher's own hand-placed order comes before any suggestion of
	//    this tool's. Pinned calls are laid out in the order they were
	//    numbered; the rest are suggested after them.
	sort.SliceStable(queue, func(a, b int) bool {
		if (queue[a].Pin > 0) != (queue[b].Pin > 0) {
			return queue[a].Pin > 0
		}
		if queue[a].Pin != queue[b].Pin {
			return queue[a].Pin < queue[b].Pin
		}
		return queue[a].ID < queue[b].ID
	})

	for len(queue) > 0 {
		index, place := r.pickNext(queue, cursor, atZone, tech, position+1)
		if index < 0 {
			// Nothing left fits. Every remaining job is reported, each with
			// the reason it personally failed and the call it was blocked
			// behind — never dropped, never silently rescheduled.
			after, afterCustomer := "", ""
			if n := len(plan.Placements); n > 0 {
				after = plan.Placements[n-1].JobID
				afterCustomer = plan.Placements[n-1].Customer
			}
			for _, job := range queue {
				kind, detail := r.whyNot(job, cursor, atZone, tech, position+1)
				plan.Conflicts = append(plan.Conflicts, r.conflict(job, kind, detail, after))
				if after != "" {
					plan.Conflicts[len(plan.Conflicts)-1].AfterCustomer = afterCustomer
				}
			}
			break
		}
		position++
		plan.Placements = append(plan.Placements, place)
		plan.IdleMinutes += place.WaitMinutes
		if place.Travel.Known {
			plan.TravelMinutes += place.Travel.Minutes
		}
		plan.WorkMinutes += place.Minutes
		cursor = place.EndAt
		atZone = place.Zone
		queue = append(queue[:index], queue[index+1:]...)
	}

	if n := len(plan.Placements); n > 0 {
		plan.FinishAt = plan.Placements[n-1].EndAt
	} else {
		plan.FinishAt = ClockUnset
	}
	return plan
}

// pickNext chooses the next call: of the ones that can still be kept, the one
// whose window closes first, with the nearest locality breaking the tie.
//
// A hand-placed call overrides all of that. If the dispatcher numbered a call
// into a position and it cannot be kept there, this does NOT quietly shuffle
// it — it reports nothing placeable, and the caller turns that into a named
// conflict. Working around an instruction somebody typed is how a tool stops
// being trusted.
func (r *Register) pickNext(queue []Job, cursor Clock, atZone string, tech Technician, position int) (int, Placement) {
	candidates := queue
	if len(queue) > 0 && queue[0].Pin > 0 {
		candidates = queue[:1]
	}

	bestIndex := -1
	var best Placement
	var bestDeadline Clock
	bestTravel := 0

	for i, job := range candidates {
		place, ok := r.tryPlace(job, cursor, atZone, tech, position)
		if !ok {
			continue
		}
		deadline := r.latestStart(job, tech)
		better := bestIndex < 0 ||
			deadline < bestDeadline ||
			(deadline == bestDeadline && place.Travel.Minutes < bestTravel)
		if !better {
			continue
		}
		if job.Pin > 0 {
			place.Pinned = true
			place.Why = append([]string{fmt.Sprintf("you placed this call at position %d by hand, so it is taken in your order and not this tool's", job.Pin)}, place.Why...)
		}
		bestIndex, best, bestDeadline, bestTravel = i, place, deadline, place.Travel.Minutes
	}
	if bestIndex < 0 {
		return -1, Placement{}
	}
	return bestIndex, best
}

// wrapBefore is the wrap-up allowance owed before a call: paperwork, loading
// the van and signing off at the previous customer. There is none before the
// first call, because the technician is leaving their own start point.
func (r *Register) wrapBefore(position int) int {
	if position <= 1 {
		return 0
	}
	return r.Settings.WrapMinutes
}

// latestStart is the last moment work can begin and still keep the promise:
// the end of the window less the planned duration, or the end of the shift when
// no window was agreed.
func (r *Register) latestStart(job Job, tech Technician) Clock {
	if job.WindowFrom.Set() {
		return job.WindowTo.Plus(-job.Minutes)
	}
	return tech.ShiftTo.Plus(-job.Minutes)
}

// tryPlace works out what would happen if this call came next, and reports
// whether it can be kept.
func (r *Register) tryPlace(job Job, cursor Clock, atZone string, tech Technician, position int) (Placement, bool) {
	leg := r.TravelBetween(atZone, job.Zone)
	if !leg.Known {
		return Placement{}, false
	}
	leave := cursor
	wrap := r.wrapBefore(position)
	arrive := leave.Plus(wrap + leg.Minutes)
	start := arrive
	wait := 0
	if job.WindowFrom.Set() && job.WindowFrom.Later(arrive) {
		wait = int(job.WindowFrom - arrive)
		start = job.WindowFrom
	}
	end := start.Plus(job.Minutes)
	if job.WindowFrom.Set() && end.Later(job.WindowTo) {
		return Placement{}, false
	}
	if end.Later(tech.ShiftTo) {
		return Placement{}, false
	}

	place := r.placement(job, position, leg)
	place.LeaveAt = leave
	place.ArriveAt = arrive
	place.WaitMinutes = wait
	place.StartAt = start
	place.EndAt = end
	place.SlackBefore = int(r.latestStart(job, tech) - arrive)

	if job.WindowFrom.Set() {
		place.Why = append(place.Why, fmt.Sprintf("the window agreed with this customer, %s to %s, closes before the other calls still on the list", job.WindowFrom, job.WindowTo))
	} else {
		place.Why = append(place.Why, "no window was agreed with this customer, so it goes after the calls that have one")
	}
	if leg.Minutes == 0 && leg.Known {
		place.Why = append(place.Why, fmt.Sprintf("%s — your estimate for that hop is nought minutes", leg.Basis))
	} else {
		place.Why = append(place.Why, fmt.Sprintf("%d min to get there: %s", leg.Minutes, leg.Basis))
	}
	if wrap > 0 {
		place.Why = append(place.Why, fmt.Sprintf("leaves the previous call at %s after your %d min wrap-up allowance", leave.Plus(wrap), wrap))
	}
	if wait > 0 {
		place.Warnings = append(place.Warnings, fmt.Sprintf("arrives %s and waits %d min at the kerb for the %s window to open", arrive, wait, job.WindowFrom))
	}
	if job.WindowFrom.Set() && place.SlackBefore >= 0 && place.SlackBefore <= 15 {
		place.Warnings = append(place.Warnings, fmt.Sprintf("only %d min of slack — anything that overruns before this breaks the promise", place.SlackBefore))
	}
	if !job.WindowFrom.Set() {
		place.Warnings = append(place.Warnings, "no arrival window has been agreed with this customer")
	}
	return place, true
}

// whyNot explains, for one job that could not be placed, what actually stopped
// it. Each branch is a different problem and gets different words.
func (r *Register) whyNot(job Job, cursor Clock, atZone string, tech Technician, position int) (string, string) {
	leg := r.TravelBetween(atZone, job.Zone)
	if !leg.Known {
		return ConflictNoTravelEstimate, fmt.Sprintf("%s. This tool will not guess, and it will not treat a missing estimate as a short drive — enter the figure under Localities and travel and plan again.", leg.Basis)
	}
	wrap := r.wrapBefore(position)
	arrive := cursor.Plus(wrap + leg.Minutes)
	if job.WindowFrom.Set() {
		latest := r.latestStart(job, tech)
		if arrive.Later(latest) {
			return ConflictWindowMissed, fmt.Sprintf("the earliest this call can be reached is %s (leave %s, %d min wrap-up, %d min travel: %s), but to finish inside the %s–%s window agreed with the customer it has to start by %s",
				arrive, cursor, wrap, leg.Minutes, leg.Basis, job.WindowFrom, job.WindowTo, latest)
		}
	}
	start := arrive
	if job.WindowFrom.Set() && job.WindowFrom.Later(arrive) {
		start = job.WindowFrom
	}
	end := start.Plus(job.Minutes)
	if end.Later(tech.ShiftTo) {
		return ConflictNoCapacity, fmt.Sprintf("%s is on shift until %s; starting this %d min call at %s would run to %s. There is no room left in the day — move it to another technician or another day.",
			tech.Name, tech.ShiftTo, job.Minutes, start, end)
	}
	return ConflictWindowMissed, fmt.Sprintf("this call cannot be fitted after %s with the travel estimates on the board", cursor)
}

// placement fills in the parts of a placement that do not depend on timing.
func (r *Register) placement(job Job, position int, leg TravelLeg) Placement {
	return Placement{
		Position:   position,
		JobID:      job.ID,
		Customer:   job.Customer,
		Phone:      job.Phone,
		Address:    job.Address,
		Zone:       job.Zone,
		ZoneName:   r.ZoneName(job.Zone),
		Service:    job.Service,
		Travel:     leg,
		Minutes:    job.Minutes,
		WindowFrom: job.WindowFrom,
		WindowTo:   job.WindowTo,
		Status:     job.Status,
		Why:        []string{},
		Warnings:   []string{},
	}
}

func (r *Register) conflict(job Job, kind, detail, after string) Conflict {
	return Conflict{
		JobID: job.ID, Customer: job.Customer, Zone: job.Zone,
		ZoneName: r.ZoneName(job.Zone), Kind: kind, Detail: detail, After: after,
	}
}

// Day is the whole board: every technician's suggested sequence, the calls
// nobody has been given, and the travel estimates that are missing.
//
// Unassigned is not a quiet corner of this structure. A call sitting
// unassigned at nine in the morning is a customer who will not be visited, and
// an empty plan that reads as a finished day is the worst thing this tool
// could do.
type Day struct {
	Day           Date        `json:"day"`
	PlanFrom      Clock       `json:"planFrom"`
	Plans         []Plan      `json:"plans"`
	Unassigned    []Job       `json:"unassigned"`
	MissingTravel []TravelLeg `json:"missingTravel"`
	Conflicts     int         `json:"conflicts"`
	Placed        int         `json:"placed"`
	Method        string      `json:"method"`
	Caveat        string      `json:"caveat"`
}

// PlanDay sequences every technician on the board.
func (r *Register) PlanDay(from Clock) Day {
	out := Day{
		Day:           r.Day,
		PlanFrom:      from,
		Plans:         []Plan{},
		Unassigned:    []Job{},
		MissingTravel: r.MissingTravel(),
		Method:        MethodName,
		Caveat:        Caveat,
	}
	for _, id := range r.TechnicianIDs() {
		plan := r.PlanFor(id, from)
		out.Conflicts += len(plan.Conflicts)
		out.Placed += len(plan.Placements)
		out.Plans = append(out.Plans, plan)
	}
	for _, job := range r.Jobs {
		if job.TechID == "" && job.Status != Cancelled {
			out.Unassigned = append(out.Unassigned, job)
		}
	}
	return out
}
