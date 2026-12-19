// Package greta connects ROADPASS to the GRETA sustainability platform
// (SUPSI, CIRCULOOS). GRETA holds the life-cycle model of the ROADPASS product
// system as two stored scenarios, AS IS (reject film disposed, virgin polymer
// modifier) and TO BE (reject film recycled into the asphalt additive).
// ROADPASS reads the scenarios' parameters (API #1, subject template) and asks
// GRETA to assess them with values computed from an organisation's own records
// (API #2, calculate-subject-scenario-simple). GRETA keeps the model and its
// background datasets; ROADPASS only sends the parameter values it measured.
package greta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// DefaultBaseURL is the partner test environment named in the integration guide.
const DefaultBaseURL = "https://api.greta.test.spslab.ch"

// Scenario identifies one stored GRETA scenario and the template it is built on.
type Scenario struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	About       string `json:"about"`
	SubjectGid  string `json:"subjectGid"`
	TemplateGid string `json:"templateGid"`
	ScenarioID  string `json:"scenarioId"`
	// URL opens the scenario in the GRETA web application.
	URL string `json:"url"`
}

// Scenarios are the two scenarios CIRCULOOS deployed for ROADPASS (GRETA API
// integration guide, December 2026).
var Scenarios = []Scenario{
	{Key: "as_is", Name: "ROADPASS – AS IS", About: "Reject film is landfilled or incinerated; the asphalt mix carries a virgin polymer modifier.",
		SubjectGid: "6b117b7f948d0b09628bc984", TemplateGid: "6b128230664304f969c5c70f", ScenarioID: "68b43883-322e-4bb1-b82c-46691a68f6a4",
		URL: "https://greta.test.spslab.ch/subject/customizations/68b43883-322e-4bb1-b82c-46691a68f6a4"},
	{Key: "to_be", Name: "ROADPASS – TO BE", About: "Reject film is recycled into the asphalt additive, which replaces most of the virgin polymer.",
		SubjectGid: "6b128b45948d0b09628bc9a0", TemplateGid: "6b12c051664304f969c5c710", ScenarioID: "42d365ab-27fb-4c97-a0b5-74cade768a1a",
		URL: "https://greta.test.spslab.ch/subject/customizations/42d365ab-27fb-4c97-a0b5-74cade768a1a"},
}

// ScenarioByKey returns the scenario with that key.
func ScenarioByKey(k string) (Scenario, bool) {
	for _, s := range Scenarios {
		if s.Key == k {
			return s, true
		}
	}
	return Scenario{}, false
}

// Parameter types of a subject template.
const (
	AmountChange = "AMOUNT_CHANGE" // a quantity, keyed by its parameter name
	FlowSwitch   = "FLOW_SWITCH"   // one option among alternative flows, keyed by a UUID
	Formula      = "FORMULA"       // parameterType of a value GRETA derives itself
)

// Option is one allowed value of a flow switch.
type Option struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Parameter is one parameter of a subject template.
type Parameter struct {
	Name          string   `json:"parameterName"`
	ParameterType string   `json:"parameterType"` // NUMERIC | FORMULA | OPTION
	Type          string   `json:"type"`          // AMOUNT_CHANGE | FLOW_SWITCH
	Value         string   `json:"value"`
	Alias         string   `json:"alias"`
	Description   string   `json:"description"`
	Unit          string   `json:"unitOfMeasure"`
	Formula       string   `json:"formula,omitempty"`
	Options       []Option `json:"options,omitempty"`
}

// Template is a GRETA subject template: the parameters a scenario may change.
type Template struct {
	Gid        string      `json:"gid"`
	Name       string      `json:"name"`
	Version    int         `json:"version"`
	Parameters []Parameter `json:"parameters"`
}

// Param returns the parameter with that name.
func (t *Template) Param(name string) (Parameter, bool) {
	for _, p := range t.Parameters {
		if p.Name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

// Switch returns the flow switch whose alias is alias (switch names are UUIDs
// that differ per template, their aliases do not).
func (t *Template) Switch(alias string) (Parameter, bool) {
	for _, p := range t.Parameters {
		if p.Type == FlowSwitch && strings.EqualFold(p.Alias, alias) {
			return p, true
		}
	}
	return Parameter{}, false
}

// Request is the body of API #2.
type Request struct {
	SubjectGid  string            `json:"subjectGid"`
	TemplateGid string            `json:"templateGid"`
	ScenarioID  string            `json:"scenarioId"`
	Parameters  map[string]string `json:"parameters"`
}

// Result is one impact result of an assessment. GRETA's simplified response is
// an array of assessment results; Name, Value and Unit are read from the
// fields it uses, Raw keeps the element as GRETA sent it.
type Result struct {
	Name   string          `json:"name"`
	Value  float64         `json:"value"`
	Unit   string          `json:"unit"`
	Phases []PhaseValue    `json:"phases,omitempty"`
	Raw    json.RawMessage `json:"raw,omitempty"`
}

// PhaseValue is one life-cycle phase's share of an impact category.
type PhaseValue struct {
	Phase string  `json:"phase"`
	Value float64 `json:"value"`
}

// lcaDTO is GRETA's LCAAssessmentResultDto: impacts per life-cycle phase.
type lcaDTO struct {
	PhaseResults []struct {
		PhaseName string `json:"phaseName"`
		Node      struct {
			ImpactList []struct {
				Name  string  `json:"name"`
				Value float64 `json:"value"`
				Unit  string  `json:"unit"`
			} `json:"impactList"`
		} `json:"nodeImpactResult"`
	} `json:"phaseResults"`
}

// parseLCA turns LCAAssessmentResultDto items into one result per impact
// category, summed over the phases, climate change first.
func parseLCA(items []json.RawMessage) []Result {
	var out []Result
	idx := map[string]int{}
	for _, it := range items {
		var d lcaDTO
		if json.Unmarshal(it, &d) != nil {
			continue
		}
		for _, ph := range d.PhaseResults {
			for _, im := range ph.Node.ImpactList {
				key := im.Name + "|" + im.Unit
				i, ok := idx[key]
				if !ok {
					i = len(out)
					idx[key] = i
					out = append(out, Result{Name: im.Name, Unit: im.Unit})
				}
				out[i].Value += im.Value
				out[i].Phases = append(out[i].Phases, PhaseValue{Phase: ph.PhaseName, Value: im.Value})
			}
		}
	}
	rank := func(n string) int {
		switch {
		case n == "climate change":
			return 0
		case strings.HasPrefix(n, "climate change"):
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(a, b int) bool {
		ra, rb := rank(out[a].Name), rank(out[b].Name)
		if ra != rb {
			return ra < rb
		}
		return out[a].Name < out[b].Name
	})
	return out
}

// Client calls the GRETA API with a bearer token.
type Client struct {
	Base  string
	token string
	HTTP  *http.Client
}

// New returns a client; base "" means DefaultBaseURL.
func New(base, token string) *Client {
	if base == "" {
		base = DefaultBaseURL
	}
	return &Client{Base: strings.TrimRight(base, "/"), token: token, HTTP: &http.Client{Timeout: 45 * time.Second}}
}

// Configured reports whether the client has a token.
func (c *Client) Configured() bool { return c != nil && c.token != "" }

// ErrNotConfigured is returned when no GRETA token is set.
var ErrNotConfigured = errors.New("GRETA is not configured (set GRETA_TOKEN or GRETA_TOKEN_FILE)")

// Template reads a subject template (API #1).
func (c *Client) Template(ctx context.Context, gid string) (*Template, error) {
	var raw struct {
		Template
		Parameters []rawParam `json:"parameters"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/subject-template/"+gid, nil, &raw); err != nil {
		return nil, err
	}
	t := raw.Template
	t.Parameters = make([]Parameter, len(raw.Parameters))
	for i, p := range raw.Parameters {
		t.Parameters[i] = p.Parameter
		t.Parameters[i].Options = p.options()
	}
	return &t, nil
}

// rawParam reads a template parameter; switch options appear under one of a
// few names depending on the GRETA version.
type rawParam struct {
	Parameter
	Values  []Option `json:"values"`
	Allowed []Option `json:"allowedValues"`
}

func (p rawParam) options() []Option {
	for _, s := range [][]Option{p.Parameter.Options, p.Values, p.Allowed} {
		if len(s) > 0 {
			return s
		}
	}
	return nil
}

// UnmarshalJSON reads an option as GRETA writes it ({"label","value"}) or
// under the other names some versions use.
func (o *Option) UnmarshalJSON(b []byte) error {
	var r struct{ Name, Alias, Label, Value, ID, Gid string }
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	o.Name, o.Value = first(r.Name, r.Alias, r.Label), first(r.Value, r.ID, r.Gid)
	return nil
}

// Calculate assesses a stored scenario with parameter overrides (API #2).
// Unlisted parameters keep the stored scenario's value.
func (c *Client) Calculate(ctx context.Context, sc Scenario, params map[string]string) ([]Result, json.RawMessage, error) {
	if params == nil {
		params = map[string]string{}
	}
	body := Request{SubjectGid: sc.SubjectGid, TemplateGid: sc.TemplateGid, ScenarioID: sc.ScenarioID, Parameters: params}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodPost, "/api/v1/subject/calculate-subject-scenario-simple?shallow=true", body, &raw); err != nil {
		return nil, nil, err
	}
	res, err := ParseResults(raw)
	return res, raw, err
}

// ParseResults reads GRETA's assessment results: an array, or an object holding
// one under a common key.
func ParseResults(raw json.RawMessage) ([]Result, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		var obj map[string]json.RawMessage
		if err2 := json.Unmarshal(raw, &obj); err2 != nil {
			return nil, fmt.Errorf("GRETA answered something that is not JSON: %w", err)
		}
		for _, k := range []string{"results", "assessmentResults", "content", "data", "items"} {
			if v, ok := obj[k]; ok && json.Unmarshal(v, &items) == nil {
				break
			}
		}
		if items == nil {
			items = []json.RawMessage{raw}
		}
	}
	if lca := parseLCA(items); len(lca) > 0 {
		return lca, nil
	}
	out := make([]Result, 0, len(items))
	for _, it := range items {
		var m map[string]any
		if json.Unmarshal(it, &m) != nil {
			continue
		}
		out = append(out, Result{
			Name:  str(m, "impactCategoryName", "indicatorName", "impactCategory", "indicator", "categoryName", "category", "methodName", "name", "alias"),
			Value: num(m, "value", "result", "amount", "score", "total", "impact"),
			Unit:  str(m, "unit", "unitOfMeasure", "unitName", "referenceUnit"),
			Raw:   it,
		})
	}
	return out, nil
}

// HTTPError is a non-2xx answer from GRETA.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("GRETA answered HTTP %d: %s", e.Status, e.Body)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("GRETA %s %s: %w", method, strings.SplitN(path, "?", 2)[0], err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(b))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return &HTTPError{Status: resp.StatusCode, Body: msg}
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("GRETA %s: %w", path, err)
	}
	return nil
}

func first(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// str returns the first string found under keys; a nested object contributes
// its own name-like field.
func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case map[string]any:
			if s := str(v, "name", "alias", "label", "symbol"); s != "" {
				return s
			}
		}
	}
	return ""
}

func num(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v
		case string:
			var f float64
			if _, err := fmt.Sscan(v, &f); err == nil {
				return f
			}
		}
	}
	return 0
}
