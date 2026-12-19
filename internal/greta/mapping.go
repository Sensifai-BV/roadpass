package greta

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/sensifai/roadpass/internal/domain"
	"github.com/sensifai/roadpass/internal/lca"
)

// Section is one finished road section of a project with its mass-allocated
// lineage figures (the GRETA-ready export's row).
type Section struct {
	ID         string  `json:"id"`
	MassKg     float64 `json:"massKg"`
	RecycledKg float64 `json:"recycledKg"`
	RejectKg   float64 `json:"rejectKg"`
	Provenance string  `json:"provenance"`
}

// Figure is one value measured in the records, with how it was obtained.
type Figure struct {
	Value      float64 `json:"value"`
	Unit       string  `json:"unit"`
	Basis      string  `json:"basis"`
	Provenance string  `json:"provenance"` // Operational | Simulated | PublicReference | mixed
	Records    int     `json:"records"`    // how many records it is computed from
}

// Figures are what a project's records say about its asphalt, per tonne of mix.
// A figure the records do not carry is absent.
type Figures struct {
	Project  string            `json:"project"`
	Country  string            `json:"country"`
	Sections int               `json:"sections"`
	AsphaltT float64           `json:"asphaltT"`
	Values   map[string]Figure `json:"values"`
}

// Figure keys.
const (
	FigBinder      = "binder_pct"        // bitumen share of the mix
	FigDosage      = "dosage_pct"        // polymer additive share of the mix
	FigRecycled    = "recycled_content"  // recycled share of the additive
	FigRejectPerT  = "reject_t_per_t"    // reject film diverted per tonne of mix
	FigLandfill    = "landfill_pct"      // share of that film otherwise landfilled
	FigHeat        = "burner_mj_per_t"   // burner fuel energy per tonne of mix
	FigDeliveryKm  = "delivery_km"       // plant-to-site haul
	FigRecycledPer = "recycled_kg_per_t" // recycled polymer laid per tonne of mix
)

// Compute derives the figures of one project from its finished sections and
// the records of their lineage (asphalt lots, additive batches, reject lots,
// deliveries). country selects the gas energy content (lca factors).
func Compute(project, country string, sections []Section, lineage []domain.Record) Figures {
	f := Figures{Project: project, Country: country, Sections: len(sections), Values: map[string]Figure{}}
	var mass, recycled, reject float64
	var secProv []string
	for _, s := range sections {
		mass += s.MassKg
		recycled += s.RecycledKg
		reject += s.RejectKg
		secProv = append(secProv, s.Provenance)
	}
	f.AsphaltT = mass / 1000

	seen := map[string]bool{}
	var lots, batches, rejects, deliveries []domain.Record
	for _, r := range lineage {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		switch r.Type {
		case domain.TypeAsphaltLot:
			lots = append(lots, r)
		case domain.TypeAdditiveBatch:
			batches = append(batches, r)
		case domain.TypeRejectLot:
			rejects = append(rejects, r)
		case domain.TypeDelivery:
			deliveries = append(deliveries, r)
		}
	}

	// Allocated quantities depend on the sections and on the upstream lots they
	// were allocated from, so they carry both labels.
	lin := func(recs []domain.Record) []string {
		out := slices.Clone(secProv)
		for _, r := range recs {
			out = append(out, r.Provenance)
		}
		return out
	}
	if mass > 0 && reject > 0 {
		f.Values[FigRejectPerT] = Figure{reject / mass, "t/t", "Reject film diverted into the additive, mass-allocated along each section's lineage, per tonne of mix laid", provenance(lin(rejects)), len(sections)}
	}
	if mass > 0 && recycled > 0 {
		f.Values[FigRecycledPer] = Figure{recycled / f.AsphaltT, "kg/t", "Recycled polymer laid, mass-allocated, per tonne of mix", provenance(lin(batches)), len(sections)}
	}
	if v, n, p := weighted(lots, "binder_pct"); n > 0 {
		f.Values[FigBinder] = Figure{v, "%", "Binder content of the asphalt lots, weighted by lot mass", p, n}
	}
	if v, n, p := weighted(lots, "dosage_pct_mix"); n > 0 {
		f.Values[FigDosage] = Figure{v, "%", "Additive dosage of the asphalt lots (share of mix mass), weighted by lot mass", p, n}
	}
	if v, n, p := weighted(batches, "recycled_content_pct"); n > 0 {
		f.Values[FigRecycled] = Figure{v, "%", "Recycled content of the additive batches, weighted by batch mass", p, n}
	}
	if v, n, p := weighted(deliveries, "distance_km"); n > 0 {
		f.Values[FigDeliveryKm] = Figure{v, "km", "Haul distance of the asphalt deliveries, weighted by load mass", p, n}
	}
	// Burner energy: recorded gas × the gas energy content of the plant's country.
	var gasMJ, gasT float64
	var gasProv []string
	for _, r := range lots {
		if g := domain.Num(r.Body, "gas_m3"); g > 0 && r.MassKg > 0 {
			gasMJ += g * lca.In("gas_kwh_per_m3", country).Value * 3.6
			gasT += r.MassKg / 1000
			gasProv = append(gasProv, r.Provenance)
		}
	}
	if gasT > 0 {
		f.Values[FigHeat] = Figure{gasMJ / gasT, "MJ/t", "Burner natural gas recorded on the asphalt lots × " + strconv.FormatFloat(lca.In("gas_kwh_per_m3", country).Value, 'f', -1, 64) +
			" kWh/m³ × 3.6 MJ/kWh, per tonne of mix", provenance(gasProv), len(gasProv)}
	}
	// Disposal route the reject film would otherwise take.
	var land, all float64
	var rejProv []string
	for _, r := range rejects {
		route := domain.Str(r.Body, "avoided_route")
		if route == "" || r.MassKg <= 0 {
			continue
		}
		all += r.MassKg
		if route == "landfill" {
			land += r.MassKg
		}
		rejProv = append(rejProv, r.Provenance)
	}
	if all > 0 {
		f.Values[FigLandfill] = Figure{land / all * 100, "%", "Share of the reject lots' mass whose recorded avoided route is landfill (the rest: incineration)", provenance(rejProv), len(rejProv)}
	}
	return f
}

// weighted is the mass-weighted mean of a numeric body field over records that carry it.
func weighted(recs []domain.Record, key string) (float64, int, string) {
	var sum, w float64
	var prov []string
	for _, r := range recs {
		v, ok := r.Body[key].(float64)
		if !ok || r.MassKg <= 0 {
			continue
		}
		sum += v * r.MassKg
		w += r.MassKg
		prov = append(prov, r.Provenance)
	}
	if w == 0 {
		return 0, 0, ""
	}
	return sum / w, len(prov), provenance(prov)
}

// provenance is the common label of the inputs, or "mixed".
func provenance(ps []string) string {
	ps = slices.Compact(slices.Sorted(slices.Values(ps)))
	switch len(ps) {
	case 0:
		return ""
	case 1:
		if ps[0] == "" {
			return "Operational"
		}
		return ps[0]
	}
	return "mixed"
}

// Override is one parameter value ROADPASS sends to a GRETA scenario.
type Override struct {
	Name       string `json:"name"`
	Alias      string `json:"alias"`
	Unit       string `json:"unit"`
	Template   string `json:"template"` // the template default (the stored scenario may differ)
	Value      string `json:"value"`
	Label      string `json:"label,omitempty"` // a flow switch: the chosen option
	Basis      string `json:"basis"`
	Provenance string `json:"provenance"`
}

// Overrides maps the figures onto a scenario's template. Only parameters the
// template holds as editable quantities (or switches) are sent; formula
// parameters are left for GRETA to derive, and a parameter with no figure
// keeps the stored scenario's value. The functional unit is one tonne of mix.
func Overrides(f Figures, sc Scenario, t *Template) []Override {
	var out []Override
	set := func(name string, v float64, fig Figure, basis string) {
		p, ok := t.Param(name)
		if !ok || p.Type != AmountChange || p.ParameterType == Formula || math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		if basis == "" {
			basis = fig.Basis
		}
		val := fmtNum(v)
		if name == "PERC_AGGREGATES" {
			// The remainder keeps every digit of the shares it closes (no 6-digit rounding).
			val = strconv.FormatFloat(math.Round(v*1e9)/1e9, 'f', -1, 64)
		}
		out = append(out, Override{Name: name, Alias: p.Alias, Unit: p.Unit, Template: p.Value, Value: val, Basis: basis, Provenance: fig.Provenance})
	}
	get := func(k string) (Figure, bool) { x, ok := f.Values[k]; return x, ok }

	if _, ok := t.Param("RF_ASPHALT"); ok {
		set("RF_ASPHALT", 1, Figure{Provenance: "PublicReference"}, "Functional unit: one tonne of asphalt mix (GRETA's per-tonne parameters)")
	}
	binder, hasBinder := get(FigBinder)
	dosage, hasDosage := get(FigDosage)
	if hasBinder {
		set("PERC_BITUMEN", binder.Value, binder, "")
	}
	if hasDosage {
		switch sc.Key {
		case "as_is":
			// Without ROADPASS the same polymer share comes from virgin modifier.
			set("PERC_LDPE_VIRGIN", dosage.Value, dosage, "AS IS: the same polymer share as the additive dosage, all virgin modifier. "+dosage.Basis)
		case "to_be":
			rc := 100.0
			if r, ok := get(FigRecycled); ok {
				rc = r.Value
			}
			src := dosage
			src.Provenance = mergeProv(dosage.Provenance, f.Values[FigRecycled].Provenance)
			set("PERC_LDPE_RECYCLED", dosage.Value*rc/100, src, "Additive dosage × recycled content ("+fmtNum(rc)+" %)")
			set("PERC_LDPE_VIRGIN", dosage.Value*(100-rc)/100, src, "Additive dosage × virgin carrier share ("+fmtNum(100-rc)+" %)")
		}
	}
	if hasBinder && hasDosage {
		src := binder
		src.Provenance = mergeProv(binder.Provenance, dosage.Provenance)
		// From the values as sent, so GRETA's mix check (PERC_TOTAL) is exactly 100.
		set("PERC_AGGREGATES", 100-sent(binder.Value)-sent(dosage.Value), src, "Closes the mix mass balance: 100 − binder − polymer")
	}
	if sc.Key == "as_is" {
		if x, ok := get(FigRejectPerT); ok {
			set("TON_WASTE_LDPE", x.Value, x, "")
		}
		if x, ok := get(FigLandfill); ok {
			set("PERC_LANDFILLED", x.Value, x, "")
		}
	}
	if x, ok := get(FigHeat); ok {
		set("MJ_HEAT", x.Value, x, "")
		if p, ok := t.Switch("heat alternatives"); ok {
			for _, o := range p.Options {
				if n := strings.ToLower(o.Name); strings.Contains(n, "natural gas") && !strings.Contains(n, "other than natural gas") {
					out = append(out, Override{Name: p.Name, Alias: p.Alias, Unit: p.Unit, Template: p.Value, Value: o.Value, Label: o.Name,
						Basis: "The asphalt lots record natural gas at the burner", Provenance: x.Provenance})
					break
				}
			}
		}
	}
	if x, ok := get(FigDeliveryKm); ok {
		set("KM_SITE", x.Value, x, "")
	}
	return out
}

// Params is the name → value map of API #2.
func Params(os []Override) map[string]string {
	m := make(map[string]string, len(os))
	for _, o := range os {
		m[o.Name] = o.Value
	}
	return m
}

func mergeProv(a, b string) string {
	if b == "" {
		return a
	}
	return provenance([]string{a, b})
}

// sent is v as fmtNum writes it.
func sent(v float64) float64 {
	x, _ := strconv.ParseFloat(fmtNum(v), 64)
	return x
}

// fmtNum writes at most 6 significant digits, no exponent for ordinary values.
func fmtNum(v float64) string {
	if v == 0 {
		return "0"
	}
	d := 6 - int(math.Floor(math.Log10(math.Abs(v)))) - 1
	if d < 0 {
		d = 0
	}
	if d > 10 {
		d = 10
	}
	s := strconv.FormatFloat(v, 'f', d, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
