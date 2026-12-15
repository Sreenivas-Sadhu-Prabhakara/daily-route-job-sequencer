package dispatch

import (
	"fmt"
	"sort"
	"strings"
)

// TravelLeg is one hop in a sequence, together with where its number came
// from. Known is false when the dispatcher has not given an estimate for this
// pair of zones, and in that case Minutes is meaningless and must not be used:
// a missing estimate is reported, never treated as nought.
type TravelLeg struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Minutes int    `json:"minutes"`
	Basis   string `json:"basis"`
	Known   bool   `json:"known"`
}

// Zone finds a zone by code.
func (r *Register) Zone(code string) (Zone, bool) {
	for _, zone := range r.Zones {
		if zone.Code == code {
			return zone, true
		}
	}
	return Zone{}, false
}

// ZoneName is the dispatcher's own name for a zone, falling back to the code
// so an unknown zone is still identifiable in a message.
func (r *Register) ZoneName(code string) string {
	if zone, found := r.Zone(code); found {
		return zone.Name
	}
	if code == "" {
		return "(no zone)"
	}
	return code
}

// Technician finds a technician by id.
func (r *Register) Technician(id string) (Technician, bool) {
	for _, tech := range r.Technicians {
		if tech.ID == id {
			return tech, true
		}
	}
	return Technician{}, false
}

// Service finds a service type by key.
func (r *Register) Service(key string) (ServiceType, bool) {
	for _, service := range r.Services {
		if service.Key == key {
			return service, true
		}
	}
	return ServiceType{}, false
}

// Job finds a job by id.
func (r *Register) Job(id string) (Job, bool) {
	for _, job := range r.Jobs {
		if job.ID == id {
			return job, true
		}
	}
	return Job{}, false
}

// TravelBetween is the dispatcher's estimate for getting from one zone to
// another, and the only source of travel time in this tool.
//
// Four answers are possible and they are all different:
//   - the same zone, using that zone's own within-zone estimate;
//   - an estimate the dispatcher entered for exactly this direction;
//   - an estimate entered for the opposite direction, used in reverse and
//     labelled as such, because traffic is not always symmetric;
//   - nothing at all, which is reported as nothing at all.
//
// It never falls back to zero and it never interpolates. There is no map here.
func (r *Register) TravelBetween(from, to string) TravelLeg {
	leg := TravelLeg{From: from, To: to}
	if from == "" || to == "" {
		leg.Basis = "one end of this hop has no zone"
		return leg
	}
	if from == to {
		zone, found := r.Zone(from)
		if !found {
			leg.Basis = fmt.Sprintf("zone %s is not on the board", from)
			return leg
		}
		if zone.WithinMinutes < 0 {
			leg.Basis = fmt.Sprintf("no within-zone estimate for %s — how long is a hop inside this locality?", zone.Name)
			return leg
		}
		leg.Minutes = zone.WithinMinutes
		leg.Known = true
		leg.Basis = fmt.Sprintf("your within-zone estimate for %s", zone.Name)
		return leg
	}
	for _, estimate := range r.Travel {
		if estimate.From == from && estimate.To == to {
			leg.Minutes = estimate.Minutes
			leg.Known = true
			leg.Basis = fmt.Sprintf("your estimate %s → %s", r.ZoneName(from), r.ZoneName(to))
			if estimate.SetBy != "" {
				leg.Basis += ", entered by " + estimate.SetBy
			}
			if !estimate.SetOn.Zero() {
				leg.Basis += " on " + estimate.SetOn.String()
			}
			return leg
		}
	}
	for _, estimate := range r.Travel {
		if estimate.From == to && estimate.To == from {
			leg.Minutes = estimate.Minutes
			leg.Known = true
			leg.Basis = fmt.Sprintf("your estimate %s → %s, used in reverse", r.ZoneName(to), r.ZoneName(from))
			return leg
		}
	}
	leg.Basis = fmt.Sprintf("no travel estimate from %s to %s", r.ZoneName(from), r.ZoneName(to))
	return leg
}

// MissingTravel lists every pair of zones that today's assigned jobs actually
// need and the dispatcher has not given an estimate for, so the gap can be
// filled before the day starts rather than discovered at eleven o'clock.
func (r *Register) MissingTravel() []TravelLeg {
	needed := map[string]TravelLeg{}
	for _, tech := range r.Technicians {
		zones := map[string]bool{}
		if tech.StartZone != "" {
			zones[tech.StartZone] = true
		}
		for _, job := range r.Jobs {
			if job.TechID == tech.ID && job.Status != Cancelled {
				zones[job.Zone] = true
			}
		}
		if len(zones) == 0 {
			continue
		}
		for from := range zones {
			for to := range zones {
				leg := r.TravelBetween(from, to)
				if leg.Known {
					continue
				}
				needed[from+"\x00"+to] = leg
			}
		}
	}
	out := make([]TravelLeg, 0, len(needed))
	for _, leg := range needed {
		out = append(out, leg)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].From != out[b].From {
			return out[a].From < out[b].From
		}
		return out[a].To < out[b].To
	})
	return out
}

// ---------- writes ----------

// PutZone adds or replaces a zone.
func (r *Register) PutZone(zone Zone) (Zone, error) {
	if err := zone.Validate(); err != nil {
		return Zone{}, err
	}
	for i := range r.Zones {
		if r.Zones[i].Code == zone.Code {
			r.Zones[i] = zone
			return zone, nil
		}
	}
	r.Zones = append(r.Zones, zone)
	r.Normalise()
	return zone, nil
}

// RemoveZone takes a zone off the board, refusing while anything still points
// at it — a job in a zone that no longer exists could not be sequenced and the
// dispatcher would be left guessing why.
func (r *Register) RemoveZone(code string) error {
	code = cleanID(code)
	for _, job := range r.Jobs {
		if job.Zone == code {
			return fmt.Errorf("job %s (%s) is in that zone — move it first", job.ID, job.Customer)
		}
	}
	for _, tech := range r.Technicians {
		if tech.StartZone == code {
			return fmt.Errorf("%s starts the day in that zone — change their start zone first", tech.Name)
		}
	}
	kept := r.Zones[:0]
	removed := false
	for _, zone := range r.Zones {
		if zone.Code == code {
			removed = true
			continue
		}
		kept = append(kept, zone)
	}
	r.Zones = kept
	if !removed {
		return fmt.Errorf("there is no zone %q on the board", code)
	}
	keptTravel := r.Travel[:0]
	for _, estimate := range r.Travel {
		if estimate.From == code || estimate.To == code {
			continue
		}
		keptTravel = append(keptTravel, estimate)
	}
	r.Travel = keptTravel
	return nil
}

// PutTravel adds or replaces one travel estimate between two zones.
func (r *Register) PutTravel(estimate TravelEstimate) (TravelEstimate, error) {
	if err := estimate.Validate(); err != nil {
		return TravelEstimate{}, err
	}
	if estimate.From == estimate.To {
		return TravelEstimate{}, fmt.Errorf("a hop inside one zone is that zone's own within-zone estimate, set on the zone itself")
	}
	if _, found := r.Zone(estimate.From); !found {
		return TravelEstimate{}, fmt.Errorf("zone %q is not on the board", estimate.From)
	}
	if _, found := r.Zone(estimate.To); !found {
		return TravelEstimate{}, fmt.Errorf("zone %q is not on the board", estimate.To)
	}
	for i := range r.Travel {
		if r.Travel[i].From == estimate.From && r.Travel[i].To == estimate.To {
			r.Travel[i] = estimate
			return estimate, nil
		}
	}
	r.Travel = append(r.Travel, estimate)
	r.Normalise()
	return estimate, nil
}

// RemoveTravel deletes one estimate.
func (r *Register) RemoveTravel(from, to string) error {
	from, to = cleanID(from), cleanID(to)
	kept := r.Travel[:0]
	removed := false
	for _, estimate := range r.Travel {
		if estimate.From == from && estimate.To == to {
			removed = true
			continue
		}
		kept = append(kept, estimate)
	}
	r.Travel = kept
	if !removed {
		return fmt.Errorf("there is no estimate from %q to %q", from, to)
	}
	return nil
}

// PutTechnician adds or replaces a technician.
func (r *Register) PutTechnician(tech Technician) (Technician, error) {
	if err := tech.Validate(); err != nil {
		return Technician{}, err
	}
	if tech.StartZone != "" {
		if _, found := r.Zone(tech.StartZone); !found {
			return Technician{}, fmt.Errorf("zone %q is not on the board", tech.StartZone)
		}
	}
	for i := range r.Technicians {
		if r.Technicians[i].ID == tech.ID {
			r.Technicians[i] = tech
			return tech, nil
		}
	}
	r.Technicians = append(r.Technicians, tech)
	r.Normalise()
	return tech, nil
}

// RemoveTechnician takes a technician off the board and unassigns their jobs
// rather than deleting the work, which would lose calls the customer is still
// expecting.
func (r *Register) RemoveTechnician(id string) (int, error) {
	id = cleanID(id)
	kept := r.Technicians[:0]
	removed := false
	for _, tech := range r.Technicians {
		if tech.ID == id {
			removed = true
			continue
		}
		kept = append(kept, tech)
	}
	r.Technicians = kept
	if !removed {
		return 0, fmt.Errorf("there is no technician %q on the board", id)
	}
	unassigned := 0
	for i := range r.Jobs {
		if r.Jobs[i].TechID == id {
			r.Jobs[i].TechID = ""
			r.Jobs[i].Pin = 0
			unassigned++
		}
	}
	return unassigned, nil
}

// PutService adds or replaces a service type and its duration estimate.
func (r *Register) PutService(service ServiceType) (ServiceType, error) {
	if err := service.Validate(); err != nil {
		return ServiceType{}, err
	}
	for i := range r.Services {
		if r.Services[i].Key == service.Key {
			r.Services[i] = service
			return service, nil
		}
	}
	r.Services = append(r.Services, service)
	r.Normalise()
	return service, nil
}

// RemoveService deletes a service type, leaving any job that used it with its
// own minutes untouched.
func (r *Register) RemoveService(key string) error {
	key = cleanID(key)
	kept := r.Services[:0]
	removed := false
	for _, service := range r.Services {
		if service.Key == key {
			removed = true
			continue
		}
		kept = append(kept, service)
	}
	r.Services = kept
	if !removed {
		return fmt.Errorf("there is no service type %q", key)
	}
	for i := range r.Jobs {
		if r.Jobs[i].Service == key {
			r.Jobs[i].Service = ""
		}
	}
	return nil
}

// PutJob adds or replaces a job. Every reference it carries has to resolve: a
// job in a zone nobody has described cannot be sequenced, so it is refused at
// the form rather than silently dropped out of the plan later.
func (r *Register) PutJob(job Job) (Job, error) {
	if job.Minutes == 0 && job.Service != "" {
		if service, found := r.Service(cleanID(job.Service)); found {
			job.Minutes = service.EstimateMinutes
		}
	}
	if err := job.Validate(); err != nil {
		return Job{}, err
	}
	if _, found := r.Zone(job.Zone); !found {
		return Job{}, fmt.Errorf("zone %q is not on the board — add the locality and its within-zone estimate first", job.Zone)
	}
	if job.Service != "" {
		if _, found := r.Service(job.Service); !found {
			return Job{}, fmt.Errorf("service type %q is not on the board", job.Service)
		}
	}
	if job.TechID != "" {
		if _, found := r.Technician(job.TechID); !found {
			return Job{}, fmt.Errorf("technician %q is not on the board", job.TechID)
		}
	}
	for i := range r.Jobs {
		if r.Jobs[i].ID == job.ID {
			// Captured start and stop times are the only facts on this board.
			// An edit that does not mention them keeps them.
			if !job.ActualStart.Set() && r.Jobs[i].ActualStart.Set() {
				job.ActualStart = r.Jobs[i].ActualStart
			}
			if !job.ActualEnd.Set() && r.Jobs[i].ActualEnd.Set() {
				job.ActualEnd = r.Jobs[i].ActualEnd
			}
			r.Jobs[i] = job
			return job, nil
		}
	}
	r.Jobs = append(r.Jobs, job)
	r.Normalise()
	return job, nil
}

// RemoveJob deletes a job outright. Cancelling is usually what is wanted — a
// cancelled job stays visible so nobody rings the customer twice.
func (r *Register) RemoveJob(id string) error {
	id = cleanID(id)
	kept := r.Jobs[:0]
	removed := false
	for _, job := range r.Jobs {
		if job.ID == id {
			removed = true
			continue
		}
		kept = append(kept, job)
	}
	r.Jobs = kept
	if !removed {
		return fmt.Errorf("there is no job %q on the board", id)
	}
	return nil
}

// Assign puts a job on a technician, or takes it off one when techID is empty.
// Pin is the dispatcher's own position for it in that technician's order; nought
// means "let the sequencer place it".
func (r *Register) Assign(jobID, techID string, pin int) (Job, error) {
	jobID = cleanID(jobID)
	techID = cleanID(techID)
	if techID != "" {
		if _, found := r.Technician(techID); !found {
			return Job{}, fmt.Errorf("technician %q is not on the board", techID)
		}
	}
	if pin < 0 || pin > 999 {
		return Job{}, fmt.Errorf("%d is not a position in the order", pin)
	}
	for i := range r.Jobs {
		if r.Jobs[i].ID != jobID {
			continue
		}
		if r.Jobs[i].Status == Done || r.Jobs[i].Status == Started {
			return Job{}, fmt.Errorf("job %s is already %s — reassigning it now would move work somebody is doing", jobID, r.Jobs[i].Status)
		}
		r.Jobs[i].TechID = techID
		r.Jobs[i].Pin = pin
		if techID == "" {
			r.Jobs[i].Pin = 0
		}
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}

// Start captures the moment work began. It refuses to overwrite a capture that
// is already there: a second tap on the button is far more likely to be a
// mistake than a correction, and the recorded times are what the duration
// estimates get corrected against.
func (r *Register) Start(jobID string, at Clock) (Job, error) {
	if !at.Set() || at.Minutes() >= MinutesPerDay {
		return Job{}, fmt.Errorf("%q is not a time of day", at.String())
	}
	for i := range r.Jobs {
		if r.Jobs[i].ID != cleanID(jobID) {
			continue
		}
		if r.Jobs[i].Status == Cancelled {
			return Job{}, fmt.Errorf("job %s was cancelled — put it back on the board before starting it", jobID)
		}
		if r.Jobs[i].ActualStart.Set() {
			return Job{}, fmt.Errorf("job %s was already started at %s — correct the captured time on the job itself if it is wrong", jobID, r.Jobs[i].ActualStart)
		}
		r.Jobs[i].ActualStart = at
		r.Jobs[i].Status = Started
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}

// Stop captures the moment work finished.
func (r *Register) Stop(jobID string, at Clock) (Job, error) {
	if !at.Set() || at.Minutes() >= MinutesPerDay {
		return Job{}, fmt.Errorf("%q is not a time of day", at.String())
	}
	for i := range r.Jobs {
		if r.Jobs[i].ID != cleanID(jobID) {
			continue
		}
		if !r.Jobs[i].ActualStart.Set() {
			return Job{}, fmt.Errorf("job %s has not been started, so there is nothing to stop", jobID)
		}
		if r.Jobs[i].ActualEnd.Set() {
			return Job{}, fmt.Errorf("job %s was already finished at %s", jobID, r.Jobs[i].ActualEnd)
		}
		if at < r.Jobs[i].ActualStart {
			return Job{}, fmt.Errorf("job %s started at %s, so it cannot have finished at %s", jobID, r.Jobs[i].ActualStart, at)
		}
		r.Jobs[i].ActualEnd = at
		r.Jobs[i].Status = Done
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}

// SetStatus moves a job between planned and cancelled. It will not fake a
// start or a finish: those come only from Start and Stop.
func (r *Register) SetStatus(jobID string, status Status) (Job, error) {
	if status != Planned && status != Cancelled {
		return Job{}, fmt.Errorf("a job becomes %s only by capturing the time — use start and stop", status)
	}
	for i := range r.Jobs {
		if r.Jobs[i].ID != cleanID(jobID) {
			continue
		}
		if r.Jobs[i].ActualStart.Set() && status == Planned {
			return Job{}, fmt.Errorf("job %s has a captured start time of %s — it cannot go back to planned", jobID, r.Jobs[i].ActualStart)
		}
		r.Jobs[i].Status = status
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}

// TechnicianIDs lists the technicians a plan should cover, with the unassigned
// pile last under the empty string.
func (r *Register) TechnicianIDs() []string {
	out := []string{}
	for _, tech := range r.Technicians {
		out = append(out, tech.ID)
	}
	sort.Strings(out)
	return out
}

// JobsFor lists a technician's jobs. An empty id means the jobs nobody has
// been given yet.
func (r *Register) JobsFor(techID string) []Job {
	out := []Job{}
	for _, job := range r.Jobs {
		if strings.TrimSpace(job.TechID) == techID {
			out = append(out, job)
		}
	}
	return out
}
