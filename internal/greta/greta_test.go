package greta

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/sensifai/roadpass/internal/domain"
)

// asIsTemplate has the shape of GRETA's ROADPASS – AS IS template (Dec 2026).
const asIsTemplate = `{"gid":"6b128230664304f969c5c70f","name":"ROADPASS - AS IS","version":5,"parameters":[
 {"parameterName":"TON_WASTE_LDPE","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"1","alias":"waste LDPE managed [ton]","unitOfMeasure":"t"},
 {"parameterName":"PERC_LANDFILLED","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"90.8","alias":"share of waste LDPE landfilled [%]","unitOfMeasure":"Item(s)"},
 {"parameterName":"PERC_INCINERATED","parameterType":"FORMULA","type":"AMOUNT_CHANGE","value":"9.2","formula":"100 - PERC_LANDFILLED"},
 {"parameterName":"KWH_ELECTRICITY","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0","unitOfMeasure":"kWh"},
 {"parameterName":"MJ_HEAT","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0","unitOfMeasure":"MJ"},
 {"parameterName":"1387fb34-3937-4f6c-a043-39ed5465ada4","parameterType":"OPTION","type":"FLOW_SWITCH","alias":"heat alternatives","value":"313e_77bd",
  "options":[{"label":"heat and power co-generation, biogas, gas engine - Spain","value":"9621_0e51"},
             {"label":"heat and power co-generation, natural gas, conventional power plant, 100MW electrical - Spain","value":"313e_77bd"}]},
 {"parameterName":"RF_ASPHALT","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"1","unitOfMeasure":"t"},
 {"parameterName":"KM_SITE","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0","unitOfMeasure":"km"},
 {"parameterName":"PERC_AGGREGATES","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0"},
 {"parameterName":"TON_AGGREGATES","parameterType":"FORMULA","type":"AMOUNT_CHANGE","value":"0","formula":"(PERC_AGGREGATES/100) * RF_ASPHALT"},
 {"parameterName":"PERC_BITUMEN","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0"},
 {"parameterName":"PERC_LDPE_VIRGIN","parameterType":"NUMERIC","type":"AMOUNT_CHANGE","value":"0"},
 {"parameterName":"PERC_TOTAL","parameterType":"FORMULA","type":"AMOUNT_CHANGE","value":"0","formula":"PERC_AGGREGATES + PERC_BITUMEN + PERC_LDPE_VIRGIN"}]}`

func toBeTemplate() *Template {
	t := &Template{Gid: "6b12c051664304f969c5c710"}
	for _, n := range []string{"RF_ASPHALT", "KM_SITE", "MJ_HEAT", "PERC_AGGREGATES", "PERC_BITUMEN", "PERC_LDPE_RECYCLED", "PERC_LDPE_VIRGIN"} {
		t.Parameters = append(t.Parameters, Parameter{Name: n, ParameterType: "NUMERIC", Type: AmountChange, Value: "0"})
	}
	t.Parameters = append(t.Parameters, Parameter{Name: "PERC_TOTAL", ParameterType: Formula, Type: AmountChange})
	return t
}

func TestClient(t *testing.T) {
	var got Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/subject-template/6b128230664304f969c5c70f":
			_, _ = io.WriteString(w, asIsTemplate)
		case "/api/v1/subject/calculate-subject-scenario-simple":
			if r.URL.Query().Get("shallow") != "true" || r.Header.Get("Content-Type") != "application/json" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = io.WriteString(w, `[{"impactCategory":{"name":"Climate change"},"value":"12.5","unit":"kg CO2 eq"},{"indicatorName":"Water use","value":3,"unitOfMeasure":"m3"}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "tok")
	tpl, err := c.Template(context.Background(), "6b128230664304f969c5c70f")
	if err != nil {
		t.Fatal(err)
	}
	if len(tpl.Parameters) != 13 {
		t.Fatalf("parameters: %d", len(tpl.Parameters))
	}
	sw, ok := tpl.Switch("Heat alternatives")
	if !ok || len(sw.Options) != 2 || sw.Options[1].Value != "313e_77bd" || sw.Options[0].Name == "" {
		t.Fatalf("switch options not read: %+v", sw)
	}

	res, raw, err := c.Calculate(context.Background(), Scenarios[0], map[string]string{"TON_WASTE_LDPE": "10"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ScenarioID != Scenarios[0].ScenarioID || got.Parameters["TON_WASTE_LDPE"] != "10" || got.SubjectGid == "" || got.TemplateGid == "" {
		t.Fatalf("request: %+v", got)
	}
	if len(raw) == 0 || len(res) != 2 || res[0].Name != "Climate change" || res[0].Value != 12.5 || res[0].Unit != "kg CO2 eq" || res[1].Unit != "m3" {
		t.Fatalf("results: %+v", res)
	}

	if _, err := New(srv.URL, "bad").Template(context.Background(), "x"); !errors.As(err, new(*HTTPError)) {
		t.Fatalf("want HTTPError, got %v", err)
	}
	if _, err := New(srv.URL, "").Template(context.Background(), "x"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("want ErrNotConfigured, got %v", err)
	}
}

func TestParseResultsWrapped(t *testing.T) {
	res, err := ParseResults(json.RawMessage(`{"results":[{"name":"GWP100","result":1.5}]}`))
	if err != nil || len(res) != 1 || res[0].Name != "GWP100" || res[0].Value != 1.5 {
		t.Fatalf("%+v %v", res, err)
	}
}

func rec(typ domain.RecordType, id string, kg float64, prov string, body map[string]any) domain.Record {
	return domain.Record{ID: id, Type: typ, MassKg: kg, Provenance: prov, Body: body}
}

func capitalLike() Figures {
	sections := []Section{
		{ID: "S1", MassKg: 1_000_000, RecycledKg: 2500, RejectKg: 3800, Provenance: "PublicReference"},
		{ID: "S2", MassKg: 1_000_000, RecycledKg: 5000, RejectKg: 7600, Provenance: "PublicReference"},
	}
	lineage := []domain.Record{
		rec(domain.TypeAsphaltLot, "L1", 1_000_000, "PublicReference", map[string]any{"binder_pct": 4.7, "dosage_pct_mix": 0.25, "gas_m3": 6000.0}),
		rec(domain.TypeAsphaltLot, "L2", 1_000_000, "PublicReference", map[string]any{"binder_pct": 4.7, "dosage_pct_mix": 0.5, "gas_m3": 6000.0}),
		rec(domain.TypeAsphaltLot, "L2", 1_000_000, "PublicReference", map[string]any{"binder_pct": 9.0}), // duplicate: ignored
		rec(domain.TypeAdditiveBatch, "A1", 7500, "Simulated", map[string]any{"recycled_content_pct": 100.0}),
		rec(domain.TypeRejectLot, "R1", 6000, "Simulated", map[string]any{"avoided_route": "landfill"}),
		rec(domain.TypeRejectLot, "R2", 4000, "Simulated", map[string]any{"avoided_route": "incineration"}),
		rec(domain.TypeDelivery, "D1", 25000, "Simulated", map[string]any{"distance_km": 12.0}),
		rec(domain.TypeDelivery, "D2", 25000, "Simulated", map[string]any{}), // no distance: skipped
	}
	return Compute("Route 740", "US", sections, lineage)
}

func val(t *testing.T, os []Override, name string) float64 {
	t.Helper()
	for _, o := range os {
		if o.Name == name {
			v, err := strconv.ParseFloat(o.Value, 64)
			if err != nil {
				t.Fatalf("%s=%q", name, o.Value)
			}
			return v
		}
	}
	t.Fatalf("%s not sent", name)
	return 0
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6*math.Max(1, math.Abs(b)) }

func TestComputeAndOverrides(t *testing.T) {
	f := capitalLike()
	if f.AsphaltT != 2000 || f.Sections != 2 {
		t.Fatalf("totals: %+v", f)
	}
	checks := map[string]float64{FigBinder: 4.7, FigDosage: 0.375, FigRecycled: 100, FigRejectPerT: 0.0057, FigLandfill: 60, FigDeliveryKm: 12,
		FigHeat: 6 * 10.62 * 3.6}
	for k, want := range checks {
		if got := f.Values[k].Value; !near(got, want) {
			t.Errorf("%s = %v, want %v", k, got, want)
		}
	}
	if f.Values[FigBinder].Provenance != "PublicReference" || f.Values[FigLandfill].Provenance != "Simulated" {
		t.Errorf("provenance: %+v", f.Values)
	}

	var asIs Template
	if err := json.Unmarshal([]byte(asIsTemplate), &asIs); err != nil {
		t.Fatal(err)
	}
	a := Overrides(f, Scenarios[0], &asIs)
	for name, want := range map[string]float64{"RF_ASPHALT": 1, "PERC_BITUMEN": 4.7, "PERC_LDPE_VIRGIN": 0.375, "PERC_AGGREGATES": 94.925,
		"TON_WASTE_LDPE": 0.0057, "PERC_LANDFILLED": 60, "KM_SITE": 12} {
		if got := val(t, a, name); !near(got, want) {
			t.Errorf("AS IS %s = %v, want %v", name, got, want)
		}
	}
	p := Params(a)
	for _, n := range []string{"PERC_INCINERATED", "TON_AGGREGATES", "PERC_TOTAL", "KWH_ELECTRICITY", "PERC_LDPE_RECYCLED"} {
		if _, ok := p[n]; ok {
			t.Errorf("%s must not be sent", n)
		}
	}
	if p["1387fb34-3937-4f6c-a043-39ed5465ada4"] != "313e_77bd" {
		t.Errorf("heat switch: %q", p["1387fb34-3937-4f6c-a043-39ed5465ada4"])
	}

	b := Overrides(f, Scenarios[1], toBeTemplate())
	if got := val(t, b, "PERC_LDPE_RECYCLED"); !near(got, 0.375) {
		t.Errorf("TO BE recycled %v", got)
	}
	if got := val(t, b, "PERC_LDPE_VIRGIN"); got != 0 {
		t.Errorf("TO BE virgin %v", got)
	}
	if _, ok := Params(b)["TON_WASTE_LDPE"]; ok {
		t.Error("TO BE has no waste parameter")
	}
	// The mix closes at 100 % in both scenarios.
	if s := val(t, b, "PERC_AGGREGATES") + val(t, b, "PERC_BITUMEN") + val(t, b, "PERC_LDPE_RECYCLED") + val(t, b, "PERC_LDPE_VIRGIN"); !near(s, 100) {
		t.Errorf("TO BE mix sums to %v", s)
	}
}

func TestOverridesSkipMissingFigures(t *testing.T) {
	var asIs Template
	_ = json.Unmarshal([]byte(asIsTemplate), &asIs)
	os := Overrides(Compute("empty", "US", nil, nil), Scenarios[0], &asIs)
	if len(os) != 1 || os[0].Name != "RF_ASPHALT" {
		t.Fatalf("only the functional unit is sent without figures: %+v", os)
	}
}

func TestFmtNum(t *testing.T) {
	for v, want := range map[float64]string{0.0057: "0.0057", 94.925: "94.925", 229.392: "229.392", 1: "1", 0: "0", 100.0 / 3: "33.3333"} {
		if got := fmtNum(v); got != want {
			t.Errorf("fmtNum(%v) = %q, want %q", v, got, want)
		}
	}
}

// TestRealTemplates maps figures onto the templates GRETA served in December 2026.
func TestRealTemplates(t *testing.T) {
	b, err := os.ReadFile("testdata/templates.json")
	if err != nil {
		t.Fatal(err)
	}
	pre, err := LoadTemplates(b)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Client: New("", ""), Preset: pre}
	plans := svc.Plans(context.Background(), capitalLike())
	if len(plans) != 2 || plans[0].Error != "" || plans[1].Error != "" {
		t.Fatalf("%+v", plans)
	}
	a, b2 := Params(plans[0].Overrides), Params(plans[1].Overrides)
	if a["1387fb34-3937-4f6c-a043-39ed5465ada4"] != "313e0e0c-ec45-43c0-855a-a035ea4507c4_77bd51eb-01fc-4624-81e4-b7e71f2ccaad" {
		t.Errorf("AS IS heat switch: %q", a["1387fb34-3937-4f6c-a043-39ed5465ada4"])
	}
	if b2["3453a0e6-5c36-468c-8ed9-1ead643b34bb"] != "b00ebf0c-c933-4f22-8817-afbb9c9eeb63_77bd51eb-01fc-4624-81e4-b7e71f2ccaad" {
		t.Errorf("TO BE heat switch: %q", b2["3453a0e6-5c36-468c-8ed9-1ead643b34bb"])
	}
	if a["TON_WASTE_LDPE"] == "" || b2["PERC_LDPE_RECYCLED"] == "" || b2["TON_WASTE_LDPE"] != "" {
		t.Errorf("scenario-specific parameters: %v / %v", a, b2)
	}
	// Kept: measured nowhere in the records.
	kept := map[string]bool{}
	for _, k := range plans[0].Kept {
		kept[k.Name] = true
	}
	for _, n := range []string{"KWH_ELECTRICITY", "PERC_RAP", "KM_BITUMEN"} {
		if !kept[n] {
			t.Errorf("%s should be kept at the stored value", n)
		}
	}
}

// TestMixClosesExactly: the shares as sent add up to exactly 100 (GRETA's PERC_TOTAL check).
func TestMixClosesExactly(t *testing.T) {
	f := Figures{Values: map[string]Figure{FigBinder: {Value: 4.7}, FigDosage: {Value: 0.40420713}}}
	var asIs Template
	_ = json.Unmarshal([]byte(asIsTemplate), &asIs)
	os := Overrides(f, Scenarios[0], &asIs)
	sum := val(t, os, "PERC_AGGREGATES") + val(t, os, "PERC_BITUMEN") + val(t, os, "PERC_LDPE_VIRGIN")
	if math.Abs(sum-100) > 1e-9 {
		t.Fatalf("mix sums to %.9f", sum)
	}
}

func TestParseRealLCAResult(t *testing.T) {
	raw, err := os.ReadFile("testdata/calc_asis.json")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ParseResults(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].Name != "climate change" || res[1].Name != "climate change: fossil" || res[2].Name != "acidification" {
		t.Fatalf("order: %+v", res)
	}
	cc := res[0]
	if cc.Unit != "kg CO2-Eq" || len(cc.Phases) != 2 || cc.Value <= 0 {
		t.Fatalf("climate change: %+v", cc)
	}
	if d := cc.Value - cc.Phases[0].Value - cc.Phases[1].Value; d > 1e-9 || d < -1e-9 {
		t.Fatalf("total %v is not the sum of phases %+v", cc.Value, cc.Phases)
	}
}
