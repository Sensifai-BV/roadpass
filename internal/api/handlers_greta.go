package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sensifai/roadpass/internal/greta"
)

// gretaOrg is the organisation the GRETA endpoints work on: the caller's, or for
// oversight viewers the one named with ?org=.
func gretaOrg(r *http.Request) string {
	if o := scope(r).OrgID; o != "" {
		return o
	}
	return principal(r.Context()).Org.ID
}

// gretaInfo: is GRETA connected, which scenarios, which projects can be assessed.
func (s *Server) gretaInfo(w http.ResponseWriter, r *http.Request) {
	projects, err := s.Greta.Projects(r.Context(), scope(r), window(r))
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": s.Greta.Client.Configured(),
		"baseUrl":    s.Greta.Client.Base,
		"scenarios":  greta.Scenarios,
		"projects":   projects,
	})
}

// gretaPlan: the figures of a project and the overrides each scenario would get.
func (s *Server) gretaPlan(w http.ResponseWriter, r *http.Request) {
	f, err := s.Greta.Figures(r.Context(), gretaOrg(r), r.URL.Query().Get("project"), window(r))
	if err != nil {
		fail(w, r, err)
		return
	}
	plans := []greta.Plan{}
	if s.Greta.Client.Configured() {
		plans = s.Greta.Plans(r.Context(), f)
	}
	writeJSON(w, http.StatusOK, map[string]any{"figures": f, "plans": plans})
}

// gretaAssess sends a project's figures to both GRETA scenarios and stores the answers.
func (s *Server) gretaAssess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project string `json:"project"`
		From    string `json:"from,omitempty"`
		To      string `json:"to,omitempty"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	q := r.URL.Query()
	if in.From != "" {
		q.Set("from", in.From)
	}
	if in.To != "" {
		q.Set("to", in.To)
	}
	r.URL.RawQuery = q.Encode()
	p := principal(r.Context())
	run, err := s.Greta.Assess(r.Context(), p.Org.ID, strings.TrimSpace(in.Project), p.Actor(), window(r))
	switch {
	case errors.Is(err, greta.ErrNotConfigured):
		writeProblem(w, r, http.StatusServiceUnavailable, "GRETA not connected", err.Error())
		return
	case errors.Is(err, greta.ErrBusy):
		writeProblem(w, r, http.StatusTooManyRequests, "Please wait", err.Error())
		return
	case err != nil:
		fail(w, r, err)
		return
	}
	_ = s.St.Audit(r.Context(), p.Org.ID, p.Actor(), "greta.assess", run.ID, map[string]any{"project": run.Figures.Project})
	writeJSON(w, http.StatusOK, run)
}

// gretaAssessments lists the stored runs, newest first.
func (s *Server) gretaAssessments(w http.ResponseWriter, r *http.Request) {
	out, err := s.St.GretaAssessments(r.Context(), gretaOrg(r), 40)
	answer(w, r, out, err)
}
