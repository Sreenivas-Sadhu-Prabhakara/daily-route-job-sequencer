package dispatch

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// This tool has no map, no geocoder and no network. It cannot measure a drive
// time and it never pretends to. Everything it knows about how long it takes to
// get from one part of town to another is a number the dispatcher typed in,
// from their own knowledge of their own city, and every figure it reports
// carries that provenance with it.
//
// The types below are therefore shaped around two separate things that are
// easy to confuse and must never be mixed: what somebody recorded as having
// happened (a job started at 09:12) and what this tool worked out from the
// dispatcher's own estimates (a job should start around 09:05). The first is
// ground truth. The second is a guess with the assumptions attached.

// Status is where a job has got to. A job is only "done" when somebody stopped
// the clock on it.
type Status string

const (
	// Planned is on the board and not yet started.
	Planned Status = "planned"
	// Started means somebody pressed start and has not pressed stop.
	Started Status = "started"
	// Done means start and stop were both captured.
	Done Status = "done"
	// Cancelled means it is off the day's work without having been done.
	Cancelled Status = "cancelled"
)

// ParseStatus validates a status coming from a form or a data file. An unknown
// value is refused rather than coerced, because a job silently reverting to
// "planned" would put a finished call back on a technician's sheet.
func ParseStatus(text string) (Status, error) {
	switch Status(strings.ToLower(strings.TrimSpace(text))) {
	case Planned:
		return Planned, nil
	case Started:
		return Started, nil
	case Done:
		return Done, nil
	case Cancelled:
		return Cancelled, nil
	}
	return "", fmt.Errorf("%q is not a job status — it is planned, started, done or cancelled", text)
}

// NotifyState tracks whether the customer has actually been told their arrival
// window. This tool cannot send anything: it has no network access at all. It
// writes the message and gives the dispatcher a link to tap on their own phone,
// and then it is the dispatcher who says whether it went.
type NotifyState string

const (
	// NotNotified is the state of a customer nobody has written to.
	NotNotified NotifyState = "none"
	// Prepared means a message exists and is waiting for the dispatcher to
	// send it from their own device. It is NOT sent.
	Prepared NotifyState = "prepared"
	// Sent means the dispatcher confirmed they sent it.
	Sent NotifyState = "sent"
)

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// cleanID normalises a hand-typed identifier to lower case with hyphens.
func cleanID(raw string) string {
	lowered := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastHyphen := false
	for _, r := range lowered {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == '/':
			if b.Len() > 0 && !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func checkID(what, raw string) (string, error) {
	id := cleanID(raw)
	if id == "" {
		return "", fmt.Errorf("a %s needs a short code — letters, digits and hyphens", what)
	}
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("%q is not usable as a %s code", raw, what)
	}
	return id, nil
}

// Zone is a locality: a neighbourhood, barangay, ward or suburb that the
// dispatcher thinks of as one place. Jobs are grouped by zone because that is
// the only geography this tool has — there are no coordinates here.
//
// WithinMinutes is the dispatcher's estimate of hopping between two jobs
// inside the same zone. It is NOT assumed to be zero: a zone with no estimate
// makes its jobs unsequenceable and says so, which is the whole point.
type Zone struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	WithinMinutes int    `json:"withinMinutes"` // -1 when the dispatcher has not given one
	Note          string `json:"note"`
}

// Validate checks a zone before it goes on the board.
func (z *Zone) Validate() error {
	code, err := checkID("zone", z.Code)
	if err != nil {
		return err
	}
	z.Code = code
	z.Name = strings.TrimSpace(z.Name)
	if z.Name == "" {
		z.Name = z.Code
	}
	if z.WithinMinutes < -1 || z.WithinMinutes > 720 {
		return fmt.Errorf("a within-zone estimate of %d minutes is not a number this tool will work with", z.WithinMinutes)
	}
	z.Note = strings.TrimSpace(z.Note)
	return nil
}

// TravelEstimate is one dispatcher-supplied figure for getting from one zone to
// another. It is an estimate by a person, not a measurement by a routing
// engine, and SetBy and SetOn exist so the board can show whose estimate it is
// and how old.
type TravelEstimate struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Minutes int    `json:"minutes"`
	SetBy   string `json:"setBy"`
	SetOn   Date   `json:"setOn"`
}

// Validate checks a travel estimate.
func (t *TravelEstimate) Validate() error {
	from, err := checkID("zone", t.From)
	if err != nil {
		return err
	}
	to, err := checkID("zone", t.To)
	if err != nil {
		return err
	}
	t.From, t.To = from, to
	if t.Minutes < 0 || t.Minutes > 720 {
		return fmt.Errorf("a travel estimate of %d minutes is not a number this tool will work with", t.Minutes)
	}
	t.SetBy = strings.TrimSpace(t.SetBy)
	return nil
}

// Technician is a person with a van and a shift. Their name and phone number
// are personal data and stay in the local data file; nothing about them is
// sent anywhere, because this tool makes no outbound request of any kind.
type Technician struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	StartZone string `json:"startZone"`
	ShiftFrom Clock  `json:"shiftFrom"`
	ShiftTo   Clock  `json:"shiftTo"`
	Skills    string `json:"skills"`
	Active    bool   `json:"active"`
}

// Validate checks a technician.
func (t *Technician) Validate() error {
	id, err := checkID("technician", t.ID)
	if err != nil {
		return err
	}
	t.ID = id
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return fmt.Errorf("technician %s needs a name", t.ID)
	}
	t.Phone = strings.TrimSpace(t.Phone)
	t.Skills = strings.TrimSpace(t.Skills)
	if strings.TrimSpace(t.StartZone) != "" {
		zone, err := checkID("zone", t.StartZone)
		if err != nil {
			return err
		}
		t.StartZone = zone
	} else {
		t.StartZone = ""
	}
	if !t.ShiftFrom.Set() || !t.ShiftTo.Set() {
		return fmt.Errorf("technician %s needs a shift start and a shift end", t.Name)
	}
	if t.ShiftFrom.Minutes() >= MinutesPerDay || t.ShiftTo.Minutes() >= MinutesPerDay {
		return fmt.Errorf("a shift has to start and end inside one day")
	}
	if !t.ShiftTo.Later(t.ShiftFrom) {
		// A night shift that runs past midnight is a different plan on a
		// different day and this tool does not model it; saying so is better
		// than quietly scheduling into negative time.
		return fmt.Errorf("%s's shift ends at %s, at or before it starts at %s — a shift across midnight is not supported", t.Name, t.ShiftTo, t.ShiftFrom)
	}
	return nil
}

// ServiceType is a kind of call with the dispatcher's own estimate of how long
// it takes. The estimate is theirs to own: the accuracy view compares it
// against the start/stop times actually captured so they can correct it.
type ServiceType struct {
	Key             string `json:"key"`
	Label           string `json:"label"`
	EstimateMinutes int    `json:"estimateMinutes"`
}

// Validate checks a service type.
func (s *ServiceType) Validate() error {
	key, err := checkID("service", s.Key)
	if err != nil {
		return err
	}
	s.Key = key
	s.Label = strings.TrimSpace(s.Label)
	if s.Label == "" {
		s.Label = s.Key
	}
	if s.EstimateMinutes < 1 || s.EstimateMinutes > 1440 {
		return fmt.Errorf("an estimate of %d minutes for %s is not a number this tool will work with", s.EstimateMinutes, s.Label)
	}
	return nil
}

// Job is one call: a customer, a place, a promised window and how long the
// dispatcher thinks it takes.
//
// The fields divide into three groups that must never be confused.
//   - What the dispatcher decided: zone, service, estimate, window, who it is
//     assigned to, and Pin if they placed it in the order by hand.
//   - What actually happened: ActualStart and ActualEnd, captured by pressing
//     start and stop. These are the only facts in here.
//   - What the customer was told: PromisedFrom/PromisedTo and Notify, so the
//     board can tell a stale promise from a kept one.
type Job struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Phone    string `json:"phone"`
	Address  string `json:"address"`
	Zone     string `json:"zone"`
	Service  string `json:"service"`
	Minutes  int    `json:"minutes"`

	WindowFrom Clock `json:"windowFrom"`
	WindowTo   Clock `json:"windowTo"`

	TechID string `json:"techId"`
	Pin    int    `json:"pin"`

	Status      Status `json:"status"`
	ActualStart Clock  `json:"actualStart"`
	ActualEnd   Clock  `json:"actualEnd"`

	Notify       NotifyState `json:"notify"`
	PromisedFrom Clock       `json:"promisedFrom"`
	PromisedTo   Clock       `json:"promisedTo"`
	PromisedAt   Clock       `json:"promisedAt"`

	Notes string `json:"notes"`
}

// Validate checks a job and fills in what can be filled in. It does not look at
// the rest of the board; Register.PutJob does that.
func (j *Job) Validate() error {
	id, err := checkID("job", j.ID)
	if err != nil {
		return err
	}
	j.ID = id
	j.Customer = strings.TrimSpace(j.Customer)
	if j.Customer == "" {
		return fmt.Errorf("job %s needs a customer name", j.ID)
	}
	j.Phone = strings.TrimSpace(j.Phone)
	j.Address = strings.TrimSpace(j.Address)
	j.Notes = strings.TrimSpace(j.Notes)

	zone, err := checkID("zone", j.Zone)
	if err != nil {
		return fmt.Errorf("job %s: %w", j.ID, err)
	}
	j.Zone = zone

	if strings.TrimSpace(j.Service) != "" {
		service, err := checkID("service", j.Service)
		if err != nil {
			return err
		}
		j.Service = service
	} else {
		j.Service = ""
	}

	if j.Minutes < 1 || j.Minutes > 1440 {
		return fmt.Errorf("job %s needs a duration estimate in minutes", j.ID)
	}

	if j.WindowFrom.Set() != j.WindowTo.Set() {
		return fmt.Errorf("job %s has half a time window — give both ends or neither", j.ID)
	}
	if j.WindowFrom.Set() {
		if j.WindowFrom.Minutes() >= MinutesPerDay || j.WindowTo.Minutes() >= MinutesPerDay {
			return fmt.Errorf("job %s has a time window outside the day", j.ID)
		}
		if !j.WindowTo.Later(j.WindowFrom) {
			return fmt.Errorf("job %s has a window that ends at %s, at or before it starts at %s", j.ID, j.WindowTo, j.WindowFrom)
		}
	}

	if strings.TrimSpace(j.TechID) != "" {
		tech, err := checkID("technician", j.TechID)
		if err != nil {
			return err
		}
		j.TechID = tech
	} else {
		j.TechID = ""
	}

	if j.Pin < 0 || j.Pin > 999 {
		return fmt.Errorf("job %s has a pinned position of %d, which is not a position", j.ID, j.Pin)
	}

	if j.Status == "" {
		j.Status = Planned
	}
	status, err := ParseStatus(string(j.Status))
	if err != nil {
		return err
	}
	j.Status = status

	if !j.ActualStart.Set() && j.ActualEnd.Set() {
		return fmt.Errorf("job %s has a finish time but no start time", j.ID)
	}
	if j.ActualStart.Set() && j.ActualEnd.Set() && j.ActualEnd < j.ActualStart {
		return fmt.Errorf("job %s finished at %s, before it started at %s", j.ID, j.ActualEnd, j.ActualStart)
	}
	if j.Notify == "" {
		j.Notify = NotNotified
	}
	switch j.Notify {
	case NotNotified, Prepared, Sent:
	default:
		return fmt.Errorf("job %s has an unknown notification state %q", j.ID, j.Notify)
	}
	return nil
}

// ActualMinutes is how long the job really took, and whether that is known at
// all. A job still running has no duration yet, and saying so is the point.
func (j Job) ActualMinutes() (int, bool) {
	if !j.ActualStart.Set() || !j.ActualEnd.Set() {
		return 0, false
	}
	return int(j.ActualEnd - j.ActualStart), true
}

// Settings are the dispatcher's own knobs.
type Settings struct {
	Firm string `json:"firm"`
	// DriftMinutes is how far a recalculated arrival may move from what the
	// customer was promised before the board calls the promise stale.
	DriftMinutes int `json:"driftMinutes"`
	// WindowMinutes is how wide an arrival window the customer is given either
	// side of the estimated arrival. A single minute is a promise nobody keeps.
	WindowMinutes int `json:"windowMinutes"`
	// WrapMinutes is paperwork, loading up and signing off between calls, on
	// top of travel.
	WrapMinutes int `json:"wrapMinutes"`
}

// DefaultSettings are deliberately modest and all editable.
func DefaultSettings() Settings {
	return Settings{DriftMinutes: 15, WindowMinutes: 30, WrapMinutes: 10}
}

// Validate checks the settings.
func (s *Settings) Validate() error {
	s.Firm = strings.TrimSpace(s.Firm)
	if s.DriftMinutes < 1 || s.DriftMinutes > 240 {
		return fmt.Errorf("a drift tolerance of %d minutes is not a number this tool will work with", s.DriftMinutes)
	}
	if s.WindowMinutes < 0 || s.WindowMinutes > 480 {
		return fmt.Errorf("an arrival window of %d minutes is not a number this tool will work with", s.WindowMinutes)
	}
	if s.WrapMinutes < 0 || s.WrapMinutes > 240 {
		return fmt.Errorf("a wrap-up allowance of %d minutes is not a number this tool will work with", s.WrapMinutes)
	}
	return nil
}

// Register is everything the tool holds: the dispatcher's geography, their
// people, their service estimates and today's jobs. It is one JSON file.
type Register struct {
	Day         Date             `json:"day"`
	Settings    Settings         `json:"settings"`
	Zones       []Zone           `json:"zones"`
	Travel      []TravelEstimate `json:"travel"`
	Technicians []Technician     `json:"technicians"`
	Services    []ServiceType    `json:"services"`
	Jobs        []Job            `json:"jobs"`
}

// New starts an empty board.
func New() *Register {
	return &Register{
		Settings:    DefaultSettings(),
		Zones:       []Zone{},
		Travel:      []TravelEstimate{},
		Technicians: []Technician{},
		Services:    []ServiceType{},
		Jobs:        []Job{},
	}
}

// Normalise puts the board in a predictable order and repairs anything a
// hand-edited file left missing. It never invents a travel estimate.
func (r *Register) Normalise() {
	if r.Settings.DriftMinutes == 0 && r.Settings.WindowMinutes == 0 && r.Settings.WrapMinutes == 0 {
		r.Settings = DefaultSettings()
	}
	if r.Zones == nil {
		r.Zones = []Zone{}
	}
	if r.Travel == nil {
		r.Travel = []TravelEstimate{}
	}
	if r.Technicians == nil {
		r.Technicians = []Technician{}
	}
	if r.Services == nil {
		r.Services = []ServiceType{}
	}
	if r.Jobs == nil {
		r.Jobs = []Job{}
	}
	for i := range r.Jobs {
		if r.Jobs[i].Status == "" {
			r.Jobs[i].Status = Planned
		}
		if r.Jobs[i].Notify == "" {
			r.Jobs[i].Notify = NotNotified
		}
	}
	sort.SliceStable(r.Zones, func(a, b int) bool { return r.Zones[a].Code < r.Zones[b].Code })
	sort.SliceStable(r.Travel, func(a, b int) bool {
		if r.Travel[a].From != r.Travel[b].From {
			return r.Travel[a].From < r.Travel[b].From
		}
		return r.Travel[a].To < r.Travel[b].To
	})
	sort.SliceStable(r.Technicians, func(a, b int) bool { return r.Technicians[a].ID < r.Technicians[b].ID })
	sort.SliceStable(r.Services, func(a, b int) bool { return r.Services[a].Key < r.Services[b].Key })
	sort.SliceStable(r.Jobs, func(a, b int) bool { return r.Jobs[a].ID < r.Jobs[b].ID })
}
