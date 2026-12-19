package greta

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sensifai/roadpass/internal/analytics"
	"github.com/sensifai/roadpass/internal/domain"
	"github.com/sensifai/roadpass/internal/store"
)

// Service computes an organisation's figures from its records and runs them
// through the GRETA scenarios.
type Service struct {
	St     *store.Store
	CH     *analytics.DB
	Client *Client
	// Preset templates by gid, used instead of API #1 (offline planning, tests).
	Preset map[string]*Template

	mu        sync.Mutex
	templates map[string]cachedTemplate
}

type cachedTemplate struct {
	t  *Template
	at time.Time
}

// templateTTL: GRETA's model changes rarely; the guide says to read the
// template once or whenever the model is updated.
const templateTTL = time.Hour

// Project is a road with finished sections in the period.
type Project struct {
	Name     string  `json:"name"`
	Sections int     `json:"sections"`
	AsphaltT float64 `json:"asphaltT"`
}

// Projects lists the organisation's roads with finished sections, largest first.
func (s *Service) Projects(ctx context.Context, sc analytics.Scope, rg analytics.Range) ([]Project, error) {
	rows, err := s.CH.GRETARows(ctx, sc, rg)
	if err != nil {
		return nil, err
	}
	by := map[string]*Project{}
	for _, r := range rows {
		p := by[r.Road]
		if p == nil {
			p = &Project{Name: r.Road}
			by[r.Road] = p
		}
		p.Sections++
		p.AsphaltT += r.MassKg / 1000
	}
	out := make([]Project, 0, len(by))
	for _, p := range by {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Project) int {
		if a.AsphaltT != b.AsphaltT {
			if a.AsphaltT > b.AsphaltT {
				return -1
			}
			return 1
		}
		return 0
	})
	return out, nil
}

// Figures computes one project's figures ("" = every finished section).
func (s *Service) Figures(ctx context.Context, orgID, project string, rg analytics.Range) (Figures, error) {
	org, err := s.St.Org(ctx, orgID)
	if err != nil {
		return Figures{}, err
	}
	rows, err := s.CH.GRETARows(ctx, analytics.Scope{OrgID: orgID}, rg)
	if err != nil {
		return Figures{}, err
	}
	var secs []Section
	var lineage []domain.Record
	for _, r := range rows {
		if project != "" && r.Road != project {
			continue
		}
		secs = append(secs, Section{ID: r.ID, MassKg: r.MassKg, RecycledKg: r.RecycledKg, RejectKg: r.RejectKg, Provenance: r.Provenance})
		g, err := s.St.Upstream(ctx, r.ID, 2000)
		if err != nil {
			return Figures{}, err
		}
		lineage = append(lineage, g.Nodes...)
	}
	name := project
	if name == "" {
		name = "All finished sections"
	}
	return Compute(name, org.Country, secs, lineage), nil
}

// Template reads a scenario's template, cached for an hour.
func (s *Service) Template(ctx context.Context, sc Scenario) (*Template, error) {
	if t, ok := s.Preset[sc.TemplateGid]; ok {
		return t, nil
	}
	s.mu.Lock()
	c, ok := s.templates[sc.TemplateGid]
	s.mu.Unlock()
	if ok && time.Since(c.at) < templateTTL {
		return c.t, nil
	}
	t, err := s.Client.Template(ctx, sc.TemplateGid)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.templates == nil {
		s.templates = map[string]cachedTemplate{}
	}
	s.templates[sc.TemplateGid] = cachedTemplate{t, time.Now()}
	s.mu.Unlock()
	return t, nil
}

// Plan is what ROADPASS would send to one scenario.
type Plan struct {
	Scenario  Scenario   `json:"scenario"`
	Overrides []Override `json:"overrides"`
	// Template parameters ROADPASS leaves at the stored value (no figure for them).
	Kept  []Parameter `json:"kept"`
	Error string      `json:"error,omitempty"`
}

// LoadTemplates reads a JSON array of templates (API #1 answers) into a preset map.
func LoadTemplates(b []byte) (map[string]*Template, error) {
	var ts []*Template
	if err := json.Unmarshal(b, &ts); err != nil {
		return nil, err
	}
	m := make(map[string]*Template, len(ts))
	for _, t := range ts {
		m[t.Gid] = t
	}
	return m, nil
}

// Plans maps the figures onto both scenarios. A scenario whose template cannot
// be read carries the error and no overrides.
func (s *Service) Plans(ctx context.Context, f Figures) []Plan {
	out := make([]Plan, len(Scenarios))
	var wg sync.WaitGroup
	for i, sc := range Scenarios {
		wg.Go(func() {
			p := Plan{Scenario: sc}
			t, err := s.Template(ctx, sc)
			if err != nil {
				p.Error = err.Error()
				out[i] = p
				return
			}
			p.Overrides = Overrides(f, sc, t)
			sent := Params(p.Overrides)
			for _, x := range t.Parameters {
				if _, ok := sent[x.Name]; !ok && x.ParameterType != Formula {
					x.Options = nil
					p.Kept = append(p.Kept, x)
				}
			}
			out[i] = p
		})
	}
	wg.Wait()
	return out
}

// Assessment is one scenario's answer.
type Assessment struct {
	Plan
	Results []Result `json:"results"`
}

// Run is one assessment of a project in both scenarios.
type Run struct {
	ID          string       `json:"id"`
	Figures     Figures      `json:"figures"`
	Assessments []Assessment `json:"assessments"`
	At          time.Time    `json:"at"`
}

// ErrBusy limits each organisation to one run at a time and a minute between runs.
var ErrBusy = errors.New("a GRETA assessment for this organisation ran less than a minute ago")

var (
	runMu   sync.Mutex
	lastRun = map[string]time.Time{}
)

// Assess computes the project's figures, sends them to both scenarios and
// stores what was sent and returned.
func (s *Service) Assess(ctx context.Context, orgID, project, actor string, rg analytics.Range) (*Run, error) {
	if !s.Client.Configured() {
		return nil, ErrNotConfigured
	}
	runMu.Lock()
	if t, ok := lastRun[orgID]; ok && time.Since(t) < time.Minute {
		runMu.Unlock()
		return nil, ErrBusy
	}
	lastRun[orgID] = time.Now()
	runMu.Unlock()

	f, err := s.Figures(ctx, orgID, project, rg)
	if err != nil {
		return nil, err
	}
	if f.Sections == 0 {
		return nil, fmt.Errorf("%w: no finished road sections for %q in this period", store.ErrNotFound, project)
	}
	run := &Run{ID: newRunID(), Figures: f, At: time.Now().UTC()}
	figJSON, _ := json.Marshal(f)
	for _, p := range s.Plans(ctx, f) {
		a := Assessment{Plan: p}

		if p.Error == "" {
			a.Results, _, err = s.Client.Calculate(ctx, p.Scenario, Params(p.Overrides))
			if err != nil {
				a.Error = err.Error()
			}
		}
		ov, _ := json.Marshal(p.Overrides)
		var res json.RawMessage
		if a.Results != nil {
			res, _ = json.Marshal(a.Results)
		}
		if err := s.St.AddGretaAssessment(ctx, orgID, store.GretaAssessment{RunID: run.ID, Project: f.Project, Scenario: p.Scenario.Key,
			ScenarioID: p.Scenario.ScenarioID, Figures: figJSON, Overrides: ov, Results: res, Error: a.Error, CreatedBy: actor}); err != nil {
			return nil, err
		}
		run.Assessments = append(run.Assessments, a)
	}
	return run, nil
}

func newRunID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "greta-" + time.Now().UTC().Format("20060102") + "-" + hex.EncodeToString(b)
}
