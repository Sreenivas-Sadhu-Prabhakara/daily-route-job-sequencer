package dispatch

import (
	"net/url"
	"strings"
	"testing"
)

func findPromise(promises []Promise, jobID string) (Promise, bool) {
	for _, promise := range promises {
		if promise.JobID == jobID {
			return promise, true
		}
	}
	return Promise{}, false
}

// A prepared message is not a sent message, and nothing in this tool may draw
// it as one. There is no sending here at all.
func TestAMessageIsPreparedNeverSent(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Customer: "Bina", Phone: "+91 98450 12345", Zone: "south",
		Service: "ac-service", Minutes: 60})

	message, err := r.PrepareMessage("j1", MustClock("09:00"))
	if err != nil {
		t.Fatal(err)
	}
	if message.Sent {
		t.Fatal("a freshly written message reported itself as sent")
	}
	// Arrival 09:30, rounded down to five minutes, plus a 30 minute window.
	if message.From != MustClock("09:30") || message.To != MustClock("10:00") {
		t.Fatalf("window %s to %s", message.From, message.To)
	}
	for _, want := range []string{"Bina", "Sunrise Cooling", "Ravi", "09:30", "10:00", "estimate", "AC service"} {
		if !strings.Contains(message.Text, want) {
			t.Fatalf("the message does not mention %q: %q", want, message.Text)
		}
	}
	if !strings.HasPrefix(message.WhatsApp, "https://wa.me/919845012345?text=") {
		t.Fatalf("whatsapp link is %q", message.WhatsApp)
	}
	if !strings.HasPrefix(message.SMS, "sms:919845012345?&body=") {
		t.Fatalf("sms link is %q", message.SMS)
	}
	decoded, err := url.QueryUnescape(strings.SplitN(message.WhatsApp, "text=", 2)[1])
	if err != nil || decoded != message.Text {
		t.Fatalf("the link does not carry the message: %v / %q", err, decoded)
	}

	job, _ := r.Job("j1")
	if job.Notify != Prepared {
		t.Fatalf("notify state is %q, want prepared", job.Notify)
	}
	if job.PromisedFrom != MustClock("09:30") {
		t.Fatalf("what was promised was not recorded: %s", job.PromisedFrom)
	}

	promises := r.Promises(MustClock("09:00"))
	promise, found := findPromise(promises, "j1")
	if !found {
		t.Fatal("no promise reported")
	}
	if !strings.Contains(promise.Action, "NOT sent") {
		t.Fatalf("a prepared message must be reported as not sent: %q", promise.Action)
	}

	if _, err := r.MarkSent("j1"); err != nil {
		t.Fatal(err)
	}
	job, _ = r.Job("j1")
	if job.Notify != Sent {
		t.Fatalf("notify state is %q", job.Notify)
	}
	if _, err := r.MarkSent("j1"); err == nil {
		t.Error("a message with nothing prepared was marked sent")
	}
}

// No phone number means nothing to tap, and the message says so rather than
// handing back a dead link.
func TestAMessageWithNoPhoneNumberSaysSo(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Customer: "Anand", Zone: "north", Minutes: 30})
	message, err := r.PrepareMessage("j1", MustClock("09:00"))
	if err != nil {
		t.Fatal(err)
	}
	if message.WhatsApp != "" || message.SMS != "" {
		t.Fatal("a link was offered for a customer with no number")
	}
	if !strings.Contains(message.Problem, "no phone number") {
		t.Fatalf("problem is %q", message.Problem)
	}
}

// The knock-on effect is the whole point: when the first call overruns, the
// customer who was promised 11:00 has to be told, and the board must say so
// rather than leaving the old window on screen.
func TestAnOverrunMakesTheNextPromiseStale(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "first", Customer: "Bina", Phone: "9845012345", Zone: "south",
		Service: "ac-service", Minutes: 60})
	addJob(t, r, Job{ID: "second", Customer: "Anand", Phone: "9845099999", Zone: "north", Minutes: 60})

	// Eight in the morning: both customers are told their windows.
	if _, err := r.Start("first", MustClock("09:30")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareMessage("second", MustClock("09:30")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MarkSent("second"); err != nil {
		t.Fatal(err)
	}
	// 09:30 start plus the 60 min estimate, 10 min wrap-up and 30 min back
	// north on the reversed estimate: 11:10.
	told, _ := r.Job("second")
	if told.PromisedFrom != MustClock("11:10") {
		t.Fatalf("the second customer was told %s, expected 11:10", told.PromisedFrom)
	}

	// The first call runs 35 minutes over.
	if _, err := r.Stop("first", MustClock("11:05")); err != nil {
		t.Fatal(err)
	}

	promise, found := findPromise(r.Promises(MustClock("11:05")), "second")
	if !found {
		t.Fatal("the promise disappeared")
	}
	if !promise.Stale {
		t.Fatalf("a promise 35 minutes adrift was not reported stale: %+v", promise)
	}
	if promise.Drift != 35 {
		t.Fatalf("drift was %d minutes", promise.Drift)
	}
	for _, want := range []string{"STALE", "11:10", "11:45", "Bina", "35 min over", "again"} {
		if !strings.Contains(promise.Action, want) {
			t.Fatalf("the action %q does not mention %q", promise.Action, want)
		}
	}
	if len(promise.Assumptions) == 0 {
		t.Fatal("a promise must carry the assumptions behind it")
	}
	joined := strings.Join(promise.Assumptions, " ")
	for _, want := range []string{"60 minutes for this call", "travel", "wrap-up"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("assumptions %q do not mention %q", joined, want)
		}
	}
}

// A promise for a call that has fallen out of the plan entirely is the loudest
// case of all, and it must not simply vanish from the board.
func TestAPromiseForAnUnplannedCallIsReported(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Customer: "Hema", Phone: "9845000000", Zone: "north", Minutes: 60,
		WindowFrom: MustClock("09:00"), WindowTo: MustClock("12:00")})
	if _, err := r.PrepareMessage("j1", MustClock("09:00")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MarkSent("j1"); err != nil {
		t.Fatal(err)
	}

	// The window closes and the call was never done.
	promise, found := findPromise(r.Promises(MustClock("13:00")), "j1")
	if !found {
		t.Fatal("a promise for an unplanned call vanished from the board")
	}
	if promise.Placed || !promise.Stale {
		t.Fatalf("promise was %+v", promise)
	}
	if !strings.Contains(promise.Action, "Ring them") {
		t.Fatalf("action is %q", promise.Action)
	}
}

// A customer who was written to and then had their job taken off every
// technician must still appear.
func TestAPromiseOnUnassignedWorkIsReported(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "j1", Customer: "Gita", Phone: "9845000000", Zone: "north", Minutes: 30})
	if _, err := r.PrepareMessage("j1", MustClock("09:00")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Assign("j1", "", 0); err != nil {
		t.Fatal(err)
	}
	promise, found := findPromise(r.Promises(MustClock("09:00")), "j1")
	if !found {
		t.Fatal("the promise vanished with the assignment")
	}
	if promise.Placed || !strings.Contains(promise.Action, "not assigned to anybody") {
		t.Fatalf("promise was %+v", promise)
	}
}

// Nothing may be promised for a call that is not in a plan.
func TestPreparingAMessageForAnUnplannableCallIsRefused(t *testing.T) {
	r := fixture(t)
	addJob(t, r, Job{ID: "out", Customer: "Hema", Phone: "98450", Zone: "far", Minutes: 30})
	_, err := r.PrepareMessage("out", MustClock("09:00"))
	if err == nil {
		t.Fatal("an arrival time was promised for a call with no travel estimate")
	}
	if !strings.Contains(err.Error(), "no travel estimate") {
		t.Fatalf("error is %q", err)
	}

	if _, err := r.PutJob(Job{ID: "loose", Customer: "A", Zone: "north", Minutes: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareMessage("loose", MustClock("09:00")); err == nil {
		t.Fatal("an arrival time was promised for a call assigned to nobody")
	}
}

func TestPromiseWindowRoundsDownOnly(t *testing.T) {
	r := fixture(t)
	for _, c := range []struct{ start, want string }{
		{"09:00", "09:00"}, {"09:01", "09:00"}, {"09:04", "09:00"},
		{"09:05", "09:05"}, {"09:59", "09:55"},
	} {
		from, to := r.PromiseWindow(Placement{StartAt: MustClock(c.start)})
		if from != MustClock(c.want) {
			t.Errorf("start %s rounded to %s, want %s", c.start, from, c.want)
		}
		if int(to-from) != r.Settings.WindowMinutes {
			t.Errorf("window width %d, want %d", int(to-from), r.Settings.WindowMinutes)
		}
		if from.Later(MustClock(c.start)) {
			t.Errorf("rounding moved the window start later, which narrows the promise")
		}
	}
}
