package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/daily-route-job-sequencer/internal/dispatch"
)

// maxBodyBytes caps every request body. The interface never sends anything
// large.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind — in particular there is no map tile server,
// no geocoder and no messaging gateway behind any of these routes.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab reading somebody's customer list.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/plan", s.handlePlan)
	s.mux.HandleFunc("GET /api/promises", s.handlePromises)
	s.mux.HandleFunc("GET /api/accuracy", s.handleAccuracy)
	s.mux.HandleFunc("GET /api/day-plan.csv", s.handleExport)

	s.mux.HandleFunc("PUT /api/zone", s.handlePutZone)
	s.mux.HandleFunc("DELETE /api/zone", s.handleDeleteZone)
	s.mux.HandleFunc("PUT /api/travel", s.handlePutTravel)
	s.mux.HandleFunc("DELETE /api/travel", s.handleDeleteTravel)
	s.mux.HandleFunc("PUT /api/technician", s.handlePutTechnician)
	s.mux.HandleFunc("DELETE /api/technician", s.handleDeleteTechnician)
	s.mux.HandleFunc("PUT /api/service", s.handlePutService)
	s.mux.HandleFunc("DELETE /api/service", s.handleDeleteService)
	s.mux.HandleFunc("PUT /api/job", s.handlePutJob)
	s.mux.HandleFunc("DELETE /api/job", s.handleDeleteJob)

	s.mux.HandleFunc("POST /api/assign", s.handleAssign)
	s.mux.HandleFunc("POST /api/start", s.handleStart)
	s.mux.HandleFunc("POST /api/stop", s.handleStop)
	s.mux.HandleFunc("POST /api/status", s.handleStatus)

	s.mux.HandleFunc("POST /api/message", s.handlePrepareMessage)
	s.mux.HandleFunc("POST /api/message-sent", s.handleMarkSent)
	s.mux.HandleFunc("DELETE /api/message", s.handleClearMessage)

	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
}

// ---------- reads ----------

type stateResponse struct {
	Today    string                    `json:"today"`
	Now      dispatch.Clock            `json:"now"`
	DataFile string                    `json:"dataFile"`
	Day      dispatch.Date             `json:"day"`
	Settings dispatch.Settings         `json:"settings"`
	Defaults dispatch.Settings         `json:"defaults"`
	Zones    []dispatch.Zone           `json:"zones"`
	Travel   []dispatch.TravelEstimate `json:"travel"`
	Techs    []dispatch.Technician     `json:"technicians"`
	Services []dispatch.ServiceType    `json:"services"`
	Jobs     []dispatch.Job            `json:"jobs"`
	Missing  []dispatch.TravelLeg      `json:"missingTravel"`
	Method   string                    `json:"method"`
	Caveat   string                    `json:"caveat"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:    dispatch.Today().String(),
		Now:      dispatch.NowClock(),
		DataFile: s.store.Path(),
		Defaults: dispatch.DefaultSettings(),
		Method:   dispatch.MethodName,
		Caveat:   dispatch.Caveat,
	}
	s.store.Read(func(board *dispatch.Register) {
		out.Day = board.Day
		out.Settings = board.Settings
		out.Zones = append([]dispatch.Zone{}, board.Zones...)
		out.Travel = append([]dispatch.TravelEstimate{}, board.Travel...)
		out.Techs = append([]dispatch.Technician{}, board.Technicians...)
		out.Services = append([]dispatch.ServiceType{}, board.Services...)
		out.Jobs = append([]dispatch.Job{}, board.Jobs...)
		out.Missing = board.MissingTravel()
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	from, err := fromParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out dispatch.Day
	s.store.Read(func(board *dispatch.Register) { out = board.PlanDay(from) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePromises(w http.ResponseWriter, r *http.Request) {
	from, err := fromParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := []dispatch.Promise{}
	s.store.Read(func(board *dispatch.Register) { out = board.Promises(from) })
	writeJSON(w, http.StatusOK, map[string]any{"promises": out})
}

type accuracyResponse struct {
	Services []dispatch.Accuracy    `json:"services"`
	Jobs     []dispatch.JobAccuracy `json:"jobs"`
}

func (s *Server) handleAccuracy(w http.ResponseWriter, r *http.Request) {
	var out accuracyResponse
	s.store.Read(func(board *dispatch.Register) {
		out.Services = board.AccuracyByService()
		out.Jobs = board.CapturedJobs()
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	from, err := fromParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The filename carries no customer, technician or job identifier.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="day-plan.csv"`)
	s.store.Read(func(board *dispatch.Register) {
		_ = dispatch.WriteDayPlanCSV(w, board, board.PlanDay(from))
	})
}

// ---------- writes ----------

func (s *Server) handlePutZone(w http.ResponseWriter, r *http.Request) {
	var in dispatch.Zone
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Zone
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.PutZone(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteZone(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if err := s.store.Write(func(board *dispatch.Register) error {
		return board.RemoveZone(code)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": code})
}

func (s *Server) handlePutTravel(w http.ResponseWriter, r *http.Request) {
	var in dispatch.TravelEstimate
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if in.SetOn.Zero() {
		in.SetOn = dispatch.Today()
	}
	var saved dispatch.TravelEstimate
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.PutTravel(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteTravel(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	from, to := strings.TrimSpace(query.Get("from")), strings.TrimSpace(query.Get("to"))
	if err := s.store.Write(func(board *dispatch.Register) error {
		return board.RemoveTravel(from, to)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"from": from, "to": to})
}

func (s *Server) handlePutTechnician(w http.ResponseWriter, r *http.Request) {
	var in dispatch.Technician
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Technician
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.PutTechnician(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteTechnician(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	unassigned := 0
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		unassigned, err = board.RemoveTechnician(id)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": id, "unassigned": unassigned})
}

func (s *Server) handlePutService(w http.ResponseWriter, r *http.Request) {
	var in dispatch.ServiceType
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.ServiceType
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.PutService(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if err := s.store.Write(func(board *dispatch.Register) error {
		return board.RemoveService(key)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": key})
}

func (s *Server) handlePutJob(w http.ResponseWriter, r *http.Request) {
	var in dispatch.Job
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.PutJob(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if err := s.store.Write(func(board *dispatch.Register) error {
		return board.RemoveJob(id)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

type assignRequest struct {
	JobID  string `json:"jobId"`
	TechID string `json:"techId"`
	Pin    int    `json:"pin"`
}

func (s *Server) handleAssign(w http.ResponseWriter, r *http.Request) {
	var in assignRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.Assign(in.JobID, in.TechID, in.Pin)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type captureRequest struct {
	JobID string         `json:"jobId"`
	At    dispatch.Clock `json:"at"`
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	s.capture(w, r, func(board *dispatch.Register, id string, at dispatch.Clock) (dispatch.Job, error) {
		return board.Start(id, at)
	})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	s.capture(w, r, func(board *dispatch.Register, id string, at dispatch.Clock) (dispatch.Job, error) {
		return board.Stop(id, at)
	})
}

func (s *Server) capture(w http.ResponseWriter, r *http.Request, fn func(*dispatch.Register, string, dispatch.Clock) (dispatch.Job, error)) {
	var in captureRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// An omitted time means "now", which is what pressing the button on a
	// doorstep means. It never means midnight.
	if !in.At.Set() {
		in.At = dispatch.NowClock()
	}
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = fn(board, in.JobID, in.At)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type statusRequest struct {
	JobID  string `json:"jobId"`
	Status string `json:"status"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	var in statusRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	status, err := dispatch.ParseStatus(in.Status)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.SetStatus(in.JobID, status)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type messageRequest struct {
	JobID string         `json:"jobId"`
	From  dispatch.Clock `json:"from"`
}

// handlePrepareMessage writes the arrival message. It does not send it: this
// program makes no outbound request of any kind, and the response says so.
//
// from is passed through exactly as the interface sent it, including when it
// is unset. The message must be written from the same plan the dispatcher is
// looking at: if the screen shows the whole shift and this handler quietly
// used "now", the time in the message would not be the time on the screen.
func (s *Server) handlePrepareMessage(w http.ResponseWriter, r *http.Request) {
	var in messageRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out dispatch.Message
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		out, err = board.PrepareMessage(in.JobID, in.From)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMarkSent(w http.ResponseWriter, r *http.Request) {
	var in messageRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.MarkSent(in.JobID)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleClearMessage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	var saved dispatch.Job
	if err := s.store.Write(func(board *dispatch.Register) error {
		var err error
		saved, err = board.ClearNotice(id)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type settingsRequest struct {
	Settings *dispatch.Settings `json:"settings"`
	Day      *dispatch.Date     `json:"day"`
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(board *dispatch.Register) error {
		if in.Settings != nil {
			if err := in.Settings.Validate(); err != nil {
				return err
			}
			board.Settings = *in.Settings
		}
		if in.Day != nil {
			board.Day = *in.Day
		}
		board.Normalise()
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- plumbing ----------

// fromParam reads the clock a plan is worked out from. Absent means the start
// of each technician's shift, which is what the dispatcher wants the night
// before; "now" or a time means from then, which is what they want at eleven
// in the morning with half the day gone.
func fromParam(r *http.Request) (dispatch.Clock, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("from"))
	switch strings.ToLower(raw) {
	case "":
		return dispatch.ClockUnset, nil
	case "now":
		return dispatch.NowClock(), nil
	}
	return dispatch.ParseClock(raw)
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
