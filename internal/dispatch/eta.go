package dispatch

import (
	"fmt"
	"net/url"
	"strings"
)

// An arrival time given to a customer is a promise, and this file treats it as
// one.
//
// Three rules hold throughout:
//
//  1. It is an estimate and it says so, in the message itself, every time. It
//     is built from a duration the dispatcher guessed and a travel time the
//     dispatcher guessed, and the customer is entitled to know that.
//  2. Nothing is sent from here. This tool makes no outbound request of any
//     kind. It writes the message and hands over a link the dispatcher taps on
//     their own phone. Until they say they sent it, it is marked prepared, and
//     prepared is never drawn as sent.
//  3. When a call ahead of it overruns, the promise behind it goes stale and
//     the board says so in plain words. Leaving a promise on screen that the
//     day has already overtaken is the failure this whole file exists to stop.

// promiseRounding is how the arrival window start is rounded: DOWN to the
// nearest five minutes. Rounding down can only widen the window the customer
// is given, never narrow it, so the promise stays at least as easy to keep as
// the arithmetic behind it.
const promiseRounding = 5

func roundDownTo5(c Clock) Clock {
	if !c.Set() {
		return c
	}
	return NewClock(c.Minutes() - c.Minutes()%promiseRounding)
}

// Promise is what one customer has been told, what the board says now, and the
// gap between the two.
type Promise struct {
	JobID    string      `json:"jobId"`
	Customer string      `json:"customer"`
	Phone    string      `json:"phone"`
	TechName string      `json:"techName"`
	Notify   NotifyState `json:"notify"`

	// ToldFrom and ToldTo are the window written into the message that was
	// prepared, and ToldAt the time of day it was written.
	ToldFrom Clock `json:"toldFrom"`
	ToldTo   Clock `json:"toldTo"`
	ToldAt   Clock `json:"toldAt"`

	// NowFrom and NowTo are the window the current plan gives. Placed is false
	// when the call did not make it into the plan at all, which is the loudest
	// thing that can happen to a promise.
	NowFrom Clock `json:"nowFrom"`
	NowTo   Clock `json:"nowTo"`
	Placed  bool  `json:"placed"`

	// Drift is signed minutes: positive means later than the customer was
	// told. Stale is true once it exceeds the dispatcher's own tolerance.
	Drift  int    `json:"drift"`
	Stale  bool   `json:"stale"`
	Action string `json:"action"`

	// Assumptions are the figures this arrival time rests on, so a customer
	// asking "are you sure?" gets an honest answer.
	Assumptions []string `json:"assumptions"`
}

// PromiseWindow is the customer-facing arrival window for a placement: the
// estimated start, rounded down to five minutes, through that plus the
// dispatcher's own window width.
func (r *Register) PromiseWindow(place Placement) (Clock, Clock) {
	from := roundDownTo5(place.StartAt)
	return from, from.Plus(r.Settings.WindowMinutes)
}

// Promises walks the whole day and reports every customer promise beside what
// the plan now says, worst first.
func (r *Register) Promises(from Clock) []Promise {
	day := r.PlanDay(from)
	out := []Promise{}
	for _, plan := range day.Plans {
		overrunsSoFar := []Overrun{}
		for _, place := range plan.Placements {
			for _, over := range plan.Overruns {
				if over.JobID == place.JobID {
					overrunsSoFar = append(overrunsSoFar, over)
				}
			}
			job, found := r.Job(place.JobID)
			if !found {
				continue
			}
			if job.Status == Done {
				continue
			}
			nowFrom, nowTo := r.PromiseWindow(place)
			out = append(out, r.promise(job, plan, place, nowFrom, nowTo, true, overrunsSoFar))
		}
		for _, clash := range plan.Conflicts {
			job, found := r.Job(clash.JobID)
			if !found {
				continue
			}
			promise := r.promise(job, plan, Placement{}, ClockUnset, ClockUnset, false, nil)
			promise.Action = fmt.Sprintf("This call is not in the plan at all: %s. Ring the customer.", clash.Detail)
			if job.Notify == Sent {
				promise.Stale = true
				promise.Action = fmt.Sprintf("This customer was told %s–%s and the call is no longer in the plan: %s. Ring them.", job.PromisedFrom, job.PromisedTo, clash.Detail)
			}
			out = append(out, promise)
		}
	}
	// Unassigned work has no promise to keep yet, but a customer who was told
	// a time and then had the job taken off a technician must not vanish.
	for _, job := range r.Jobs {
		if job.TechID != "" || job.Status == Cancelled || job.Notify == NotNotified {
			continue
		}
		promise := r.promise(job, Plan{}, Placement{}, ClockUnset, ClockUnset, false, nil)
		promise.Stale = job.Notify == Sent
		promise.Action = "This customer has been written to but the call is not assigned to anybody. Assign it or ring them."
		out = append(out, promise)
	}
	return out
}

func (r *Register) promise(job Job, plan Plan, place Placement, nowFrom, nowTo Clock, placed bool, overruns []Overrun) Promise {
	promise := Promise{
		JobID: job.ID, Customer: job.Customer, Phone: job.Phone,
		TechName: plan.TechName, Notify: job.Notify,
		ToldFrom: job.PromisedFrom, ToldTo: job.PromisedTo, ToldAt: job.PromisedAt,
		NowFrom: nowFrom, NowTo: nowTo, Placed: placed,
		Assumptions: []string{},
	}
	if !placed {
		return promise
	}

	promise.Assumptions = append(promise.Assumptions,
		fmt.Sprintf("your estimate of %d minutes for this call", job.Minutes))
	if place.Travel.Known {
		promise.Assumptions = append(promise.Assumptions,
			fmt.Sprintf("%d minutes of travel to get there — %s", place.Travel.Minutes, place.Travel.Basis))
	}
	if r.Settings.WrapMinutes > 0 && place.Position > 1 {
		promise.Assumptions = append(promise.Assumptions,
			fmt.Sprintf("your %d minute wrap-up allowance after the previous call", r.Settings.WrapMinutes))
	}
	if place.Position > 1 {
		promise.Assumptions = append(promise.Assumptions,
			fmt.Sprintf("the %d call(s) ahead of it today running to estimate", place.Position-1))
	}
	promise.Assumptions = append(promise.Assumptions,
		fmt.Sprintf("the window start rounded down to the nearest %d minutes", promiseRounding))

	switch job.Notify {
	case NotNotified:
		promise.Action = "Nothing has been written to this customer yet."
		return promise
	case Prepared:
		promise.Action = "A message was prepared and is NOT sent. Send it from your own phone, then mark it sent here."
	case Sent:
		promise.Action = "The customer has been told this window."
	}

	if !job.PromisedFrom.Set() {
		return promise
	}
	promise.Drift = int(nowFrom - job.PromisedFrom)
	if promise.Drift > r.Settings.DriftMinutes || promise.Drift < -r.Settings.DriftMinutes {
		promise.Stale = true
		word := "later"
		size := promise.Drift
		if size < 0 {
			word, size = "earlier", -size
		}
		cause := ""
		if len(overruns) > 0 {
			parts := []string{}
			for _, over := range overruns {
				if over.Over <= 0 {
					continue
				}
				parts = append(parts, fmt.Sprintf("%s ran %d min over", over.Customer, over.Over))
			}
			if len(parts) > 0 {
				cause = " (" + strings.Join(parts, "; ") + ")"
			}
		}
		if job.Notify == Sent {
			promise.Action = fmt.Sprintf("STALE: this customer was told %s–%s and the plan now says %s–%s, %d min %s%s. Write to them again.",
				job.PromisedFrom, job.PromisedTo, nowFrom, nowTo, size, word, cause)
		} else {
			promise.Action = fmt.Sprintf("The prepared message says %s–%s but the plan now says %s–%s, %d min %s%s. Prepare it again before you send it.",
				job.PromisedFrom, job.PromisedTo, nowFrom, nowTo, size, word, cause)
		}
	}
	return promise
}

// Message is a customer message this tool has written and has NOT sent. There
// is no sending here: no network call of any kind is made by this program. The
// links are for the dispatcher to tap on their own device, with their own
// WhatsApp or messaging app and their own number.
type Message struct {
	JobID    string `json:"jobId"`
	Customer string `json:"customer"`
	Phone    string `json:"phone"`
	From     Clock  `json:"from"`
	To       Clock  `json:"to"`
	Text     string `json:"text"`
	// WhatsApp and SMS are empty when there is no phone number, and Problem
	// then says why. An empty link must never read as a sent message.
	WhatsApp string `json:"whatsapp"`
	SMS      string `json:"sms"`
	Problem  string `json:"problem"`
	// Sent is always false. It is in the payload so no screen has to guess.
	Sent bool `json:"sent"`
}

// digitsOnly reduces a phone number to the digits a wa.me link needs. It does
// not add a country code: guessing one would send somebody's message to a
// stranger.
func digitsOnly(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ComposeMessage writes the arrival message for one placed call.
func (r *Register) ComposeMessage(job Job, techName string, from, to Clock) Message {
	firm := r.Settings.Firm
	if firm == "" {
		firm = "our service team"
	}
	who := "our technician"
	if techName != "" {
		who = "our technician " + techName
	}
	what := ""
	if service, found := r.Service(job.Service); found {
		what = " for your " + service.Label
	}

	text := fmt.Sprintf("Hello %s, this is %s. We expect %s to reach you between %s and %s today%s. This is our estimate, not a fixed appointment — we will message you again if it changes.",
		job.Customer, firm, who, from, to, what)

	message := Message{
		JobID: job.ID, Customer: job.Customer, Phone: job.Phone,
		From: from, To: to, Text: text, Sent: false,
	}
	digits := digitsOnly(job.Phone)
	if digits == "" {
		message.Problem = "There is no phone number on this job, so there is nothing to tap. Add the number, or ring the customer."
		return message
	}
	encoded := url.QueryEscape(text)
	message.WhatsApp = "https://wa.me/" + digits + "?text=" + encoded
	message.SMS = "sms:" + digits + "?&body=" + encoded
	return message
}

// PrepareMessage writes the message for a job and records what it says, so the
// board can later tell a kept promise from one the day overtook. It marks the
// job prepared. It does not send anything and cannot.
func (r *Register) PrepareMessage(jobID string, from Clock) (Message, error) {
	jobID = cleanID(jobID)
	job, found := r.Job(jobID)
	if !found {
		return Message{}, fmt.Errorf("there is no job %q on the board", jobID)
	}
	if job.TechID == "" {
		return Message{}, fmt.Errorf("job %s is not assigned to anybody, so there is no arrival time to promise", jobID)
	}
	if job.Status == Cancelled {
		return Message{}, fmt.Errorf("job %s is cancelled", jobID)
	}
	plan := r.PlanFor(job.TechID, from)
	for _, place := range plan.Placements {
		if place.JobID != jobID {
			continue
		}
		windowFrom, windowTo := r.PromiseWindow(place)
		message := r.ComposeMessage(job, plan.TechName, windowFrom, windowTo)
		for i := range r.Jobs {
			if r.Jobs[i].ID == jobID {
				r.Jobs[i].PromisedFrom = windowFrom
				r.Jobs[i].PromisedTo = windowTo
				r.Jobs[i].PromisedAt = from
				if !from.Set() {
					r.Jobs[i].PromisedAt = NowClock()
				}
				r.Jobs[i].Notify = Prepared
			}
		}
		return message, nil
	}
	for _, clash := range plan.Conflicts {
		if clash.JobID == jobID {
			return Message{}, fmt.Errorf("job %s is not in %s's plan, so this tool will not promise the customer a time: %s", jobID, plan.TechName, clash.Detail)
		}
	}
	return Message{}, fmt.Errorf("job %s is not in %s's plan", jobID, plan.TechName)
}

// MarkSent records that the dispatcher sent the prepared message from their own
// device. Only the person who tapped the link can say this; the tool never
// says it for them.
func (r *Register) MarkSent(jobID string) (Job, error) {
	jobID = cleanID(jobID)
	for i := range r.Jobs {
		if r.Jobs[i].ID != jobID {
			continue
		}
		if r.Jobs[i].Notify != Prepared {
			return Job{}, fmt.Errorf("job %s has no prepared message to mark as sent — prepare one first", jobID)
		}
		r.Jobs[i].Notify = Sent
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}

// ClearNotice takes a message back to not-written, for when the dispatcher
// prepared one and decided against it.
func (r *Register) ClearNotice(jobID string) (Job, error) {
	jobID = cleanID(jobID)
	for i := range r.Jobs {
		if r.Jobs[i].ID != jobID {
			continue
		}
		r.Jobs[i].Notify = NotNotified
		r.Jobs[i].PromisedFrom = ClockUnset
		r.Jobs[i].PromisedTo = ClockUnset
		r.Jobs[i].PromisedAt = ClockUnset
		return r.Jobs[i], nil
	}
	return Job{}, fmt.Errorf("there is no job %q on the board", jobID)
}
