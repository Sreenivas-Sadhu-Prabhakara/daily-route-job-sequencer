package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/daily-route-job-sequencer/internal/dispatch"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(store, fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html>")}})
}

func call(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, request)
	return recorder
}

func mustCall(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	got := call(t, s, method, path, body)
	if got.Code != http.StatusOK {
		t.Fatalf("%s %s -> %d: %s", method, path, got.Code, got.Body.String())
	}
	return got
}

func seed(t *testing.T, s *Server) {
	t.Helper()
	mustCall(t, s, "PUT", "/api/zone", map[string]any{"code": "north", "name": "North ward", "withinMinutes": 10})
	mustCall(t, s, "PUT", "/api/zone", map[string]any{"code": "south", "name": "South ward", "withinMinutes": 15})
	mustCall(t, s, "PUT", "/api/travel", map[string]any{"from": "north", "to": "south", "minutes": 30, "setBy": "Meena"})
	mustCall(t, s, "PUT", "/api/service", map[string]any{"key": "ac-service", "label": "AC service", "estimateMinutes": 60})
	mustCall(t, s, "PUT", "/api/technician", map[string]any{
		"id": "ravi", "name": "Ravi", "startZone": "north",
		"shiftFrom": "09:00", "shiftTo": "17:00", "active": true,
	})
}

func TestAPIPlansADay(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Bina", "phone": "9845012345", "zone": "south",
		"service": "ac-service", "minutes": 60, "techId": "ravi",
		"windowFrom": "09:00", "windowTo": "12:00",
	})

	var day dispatch.Day
	raw := mustCall(t, s, "GET", "/api/plan?from=09:00", nil)
	if err := json.Unmarshal(raw.Body.Bytes(), &day); err != nil {
		t.Fatal(err)
	}
	if len(day.Plans) != 1 || len(day.Plans[0].Placements) != 1 {
		t.Fatalf("day was %+v", day)
	}
	if day.Plans[0].Placements[0].ArriveAt != dispatch.MustClock("09:30") {
		t.Fatalf("arrives %s", day.Plans[0].Placements[0].ArriveAt)
	}
	if day.Caveat == "" || !strings.Contains(day.Caveat, "no map") {
		t.Fatalf("the API did not carry the caveat: %q", day.Caveat)
	}
}

// A field the interface leaves out must not become midnight. This is the bug
// the Clock type exists to stop and the API is where it would appear.
func TestAnOmittedTimeIsNotMidnight(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	raw := mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Anand", "zone": "north", "minutes": 30, "techId": "ravi",
	})
	var job dispatch.Job
	if err := json.Unmarshal(raw.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.WindowFrom.Set() || job.ActualStart.Set() || job.PromisedFrom.Set() {
		t.Fatalf("a time nobody gave came back set: %+v", job)
	}
	if job.Status != dispatch.Planned || job.Notify != dispatch.NotNotified {
		t.Fatalf("job defaults are %q / %q", job.Status, job.Notify)
	}
}

// Prepared is never sent, and the API has to say which it is.
func TestAPIPreparesAMessageWithoutSendingIt(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Bina", "phone": "9845012345", "zone": "south",
		"minutes": 60, "techId": "ravi",
	})

	raw := mustCall(t, s, "POST", "/api/message", map[string]any{"jobId": "j1", "from": "09:00"})
	var message dispatch.Message
	if err := json.Unmarshal(raw.Body.Bytes(), &message); err != nil {
		t.Fatal(err)
	}
	if message.Sent {
		t.Fatal("the API reported a message as sent")
	}
	if !strings.HasPrefix(message.WhatsApp, "https://wa.me/") {
		t.Fatalf("whatsapp link is %q", message.WhatsApp)
	}

	raw = mustCall(t, s, "GET", "/api/promises?from=09:00", nil)
	if !strings.Contains(raw.Body.String(), "NOT sent") {
		t.Fatalf("promises did not report the message as unsent: %s", raw.Body.String())
	}

	mustCall(t, s, "POST", "/api/message-sent", map[string]any{"jobId": "j1"})
	if got := call(t, s, "POST", "/api/message-sent", map[string]any{"jobId": "j1"}); got.Code != http.StatusBadRequest {
		t.Fatalf("marking an already-sent message sent again gave %d", got.Code)
	}
}

func TestAPICapturesStartAndStop(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Anand", "zone": "north", "service": "ac-service",
		"minutes": 60, "techId": "ravi",
	})
	mustCall(t, s, "POST", "/api/start", map[string]any{"jobId": "j1", "at": "09:05"})
	mustCall(t, s, "POST", "/api/stop", map[string]any{"jobId": "j1", "at": "10:35"})

	raw := mustCall(t, s, "GET", "/api/accuracy", nil)
	var out accuracyResponse
	if err := json.Unmarshal(raw.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Jobs) != 1 || out.Jobs[0].Actual != 90 || out.Jobs[0].Over != 30 {
		t.Fatalf("captured jobs: %+v", out.Jobs)
	}
	found := false
	for _, row := range out.Services {
		if row.Service == "ac-service" {
			found = true
			if row.Unknown || row.MeanMin != 90 {
				t.Fatalf("service row is %+v", row)
			}
		}
	}
	if !found {
		t.Fatalf("no row for the service type: %+v", out.Services)
	}

	if got := call(t, s, "POST", "/api/start", map[string]any{"jobId": "j1", "at": "11:00"}); got.Code != http.StatusBadRequest {
		t.Fatalf("restarting a finished job gave %d", got.Code)
	}
}

func TestAPIRefusesBadInput(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	cases := []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/job", map[string]any{"id": "j1", "customer": "A", "zone": "atlantis", "minutes": 30}},
		{"PUT", "/api/job", map[string]any{"id": "j1", "customer": "A", "zone": "north", "minutes": 30, "windowFrom": "25:00", "windowTo": "26:00"}},
		{"PUT", "/api/technician", map[string]any{"id": "x", "name": "X", "startZone": "north", "shiftFrom": "17:00", "shiftTo": "09:00"}},
		{"PUT", "/api/travel", map[string]any{"from": "north", "to": "north", "minutes": 5}},
		{"PUT", "/api/settings", map[string]any{"settings": map[string]any{"driftMinutes": 0, "windowMinutes": 30, "wrapMinutes": 10}}},
		{"POST", "/api/assign", map[string]any{"jobId": "nope", "techId": "ravi"}},
		{"POST", "/api/status", map[string]any{"jobId": "nope", "status": "done"}},
		{"DELETE", "/api/zone?code=north", nil},
		{"PUT", "/api/job", map[string]any{"id": "j1", "customer": "A", "zone": "north", "minutes": 30, "surprise": true}},
	}
	for _, c := range cases {
		if got := call(t, s, c.method, c.path, c.body); got.Code != http.StatusBadRequest {
			t.Errorf("%s %s gave %d, want 400 — %s", c.method, c.path, got.Code, got.Body.String())
		}
	}
	if got := call(t, s, "GET", "/api/plan?from=half+nine", nil); got.Code != http.StatusBadRequest {
		t.Errorf("an unparseable time gave %d", got.Code)
	}
}

func TestExportCarriesNoIdentifierInTheFilename(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Bina", "phone": "9845012345", "zone": "south",
		"minutes": 60, "techId": "ravi",
	})
	raw := mustCall(t, s, "GET", "/api/day-plan.csv", nil)
	disposition := raw.Header().Get("Content-Disposition")
	if !strings.Contains(disposition, `filename="day-plan.csv"`) {
		t.Fatalf("disposition is %q", disposition)
	}
	for _, leak := range []string{"Bina", "j1", "ravi", "9845"} {
		if strings.Contains(disposition, leak) {
			t.Fatalf("the filename leaks %q", leak)
		}
	}
	if !strings.Contains(raw.Body.String(), "not an optimal route") {
		t.Fatal("the exported sheet does not carry the caveat")
	}
}

func TestStateCarriesMissingTravelAndTheCaveat(t *testing.T) {
	s := newTestServer(t)
	seed(t, s)
	mustCall(t, s, "PUT", "/api/zone", map[string]any{"code": "far", "name": "Outer village", "withinMinutes": 20})
	mustCall(t, s, "PUT", "/api/job", map[string]any{
		"id": "j1", "customer": "Hema", "zone": "far", "minutes": 30, "techId": "ravi",
	})
	raw := mustCall(t, s, "GET", "/api/state", nil)
	var state stateResponse
	if err := json.Unmarshal(raw.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Missing) == 0 {
		t.Fatal("the state does not report the missing travel estimates")
	}
	if state.Caveat == "" || state.Method == "" {
		t.Fatal("the state carries no caveat")
	}
	if state.Defaults.DriftMinutes == 0 {
		t.Fatal("the state carries no defaults")
	}
}

func TestSecurityHeadersAndIndex(t *testing.T) {
	s := newTestServer(t)
	got := mustCall(t, s, "GET", "/", nil)
	if got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("nosniff is missing")
	}
	if got.Header().Get("Cache-Control") != "no-store" {
		t.Error("no-store is missing")
	}
}
