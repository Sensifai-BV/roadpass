import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Play, PlugZap } from "lucide-react";
import { api, qs } from "../lib/api";
import { useMe, useRange } from "../lib/hooks";
import { num } from "../lib/format";
import { Card, Empty, ErrorBox, Skel } from "./ui";
import { ImpactComparison } from "./ImpactComparison";

interface Scenario { key: string; name: string; about: string; scenarioId: string; url: string }
interface Project { name: string; sections: number; asphaltT: number }
interface Info { configured: boolean; baseUrl: string; scenarios: Scenario[]; projects: Project[] }
interface Figure { value: number; unit: string; basis: string; provenance: string; records: number }
interface Figures { project: string; country: string; sections: number; asphaltT: number; values: Record<string, Figure> }
interface Override { name: string; alias: string; unit: string; template: string; value: string; label?: string; basis: string; provenance: string }
interface Plan { scenario: Scenario; overrides: Override[] | null; kept: { parameterName: string; alias: string }[] | null; error?: string }
interface Result { name: string; value: number; unit: string; phases?: { phase: string; value: number }[] }
interface Assessment { runId: string; project: string; scenario: string; results: Result[] | null; error?: string; createdAt: string }

const FIGURES: [string, string][] = [
  ["binder_pct", "Binder content"], ["dosage_pct", "Additive dosage"], ["recycled_content", "Recycled content of the additive"],
  ["recycled_kg_per_t", "Recycled polymer laid"], ["reject_t_per_t", "Reject film diverted"], ["landfill_pct", "Otherwise landfilled"],
  ["burner_mj_per_t", "Burner energy"], ["delivery_km", "Haul to site"],
];

// sig shows four significant digits (per-tonne figures can be small).
const sig = (x: number) => Number.isFinite(x) ? Number(x.toPrecision(4)).toLocaleString("en-GB", { maximumFractionDigits: 8 }) : "—";

function Prov({ p }: { p: string }) {
  const cls = p === "Operational" ? "chip chip-good" : p === "PublicReference" ? "chip" : "chip chip-warning";
  return <span className={cls}>{p === "PublicReference" ? "Public reference" : p || "—"}</span>;
}

// GretaPanel sends a project's figures to the two GRETA scenarios CIRCULOOS keeps for ROADPASS.
export function GretaPanel() {
  const qc = useQueryClient();
  const range = useRange();
  const me = useMe().data;
  const win = { from: range.from, to: range.to };
  const info = useQuery({ queryKey: ["greta", win], queryFn: () => api.get<Info>(`/greta${qs(win)}`) });
  const [project, setProject] = useState("");
  const projects = info.data?.projects ?? [];
  useEffect(() => {
    if (projects.length && !projects.some((p) => p.name === project)) setProject(projects[0].name);
  }, [projects, project]);
  const plan = useQuery({
    queryKey: ["greta-plan", project, win], enabled: !!project,
    queryFn: () => api.get<{ figures: Figures; plans: Plan[] }>(`/greta/plan${qs({ project, ...win })}`),
  });
  const history = useQuery({ queryKey: ["greta-runs"], queryFn: () => api.get<Assessment[]>("/greta/assessments") });
  const assess = useMutation({
    mutationFn: () => api.send("POST", "/greta/assess", { project, ...win }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["greta-runs"] }),
  });
  const latest = useMemo(() => {
    const out: Record<string, Assessment> = {};
    for (const a of history.data ?? []) if (a.project === project && !out[a.scenario]) out[a.scenario] = a;
    return out;
  }, [history.data, project]);
  const canRun = !!me && me.user.role !== "viewer" && !!info.data?.configured;

  if (info.isLoading) return <Card title="GRETA life-cycle assessment"><Skel h={160} /></Card>;
  if (info.error) return <Card title="GRETA life-cycle assessment"><ErrorBox error={info.error} /></Card>;
  const f = plan.data?.figures;

  return (
    <Card title="GRETA life-cycle assessment" help="GRETA (CIRCULOOS) holds the life-cycle model of this product system as two stored scenarios. ROADPASS computes the parameters from your records and asks GRETA to assess both; GRETA keeps the model and its background datasets."
      sub="Your project's figures, per tonne of mix, sent to the AS IS and TO BE scenarios."
      action={
        <div className="flex flex-wrap items-center gap-2">
          {!info.data?.configured && <span className="chip chip-warning"><PlugZap size={12} />Not connected</span>}
          <select className="input h-9 w-auto max-w-[260px]" aria-label="Project" value={project} onChange={(e) => setProject(e.target.value)}>
            {projects.map((p) => <option key={p.name} value={p.name}>{p.name} · {num(p.asphaltT)} t</option>)}
          </select>
          <button className="btn btn-primary" disabled={!canRun || !project || assess.isPending} onClick={() => assess.mutate()}
            title={info.data?.configured ? undefined : "Set GRETA_TOKEN on the server to connect GRETA"}>
            <Play size={14} /> {assess.isPending ? "Assessing…" : "Assess in GRETA"}
          </button>
        </div>
      }>
      {!projects.length ? (
        <Empty title="No finished road sections in this period">GRETA assesses finished sections; widen the time range.</Empty>
      ) : (
        <div className="flex flex-col gap-5">
          {assess.error ? <ErrorBox error={assess.error} /> : null}
          {plan.error ? <ErrorBox error={plan.error} /> : null}
          {plan.isLoading || !f ? <Skel h={180} /> : (
            <>
              <div>
                <p className="mb-2 text-[12.5px] text-text-2">{f.sections} finished {f.sections === 1 ? "section" : "sections"}, {num(f.asphaltT, 1)} t of mix ({f.country}). Each figure is computed from the records along the sections' lineage.</p>
                <table className="table">
                  <thead><tr><th>Figure</th><th className="text-right">Value</th><th>Source</th><th>How</th></tr></thead>
                  <tbody>
                    {FIGURES.filter(([k]) => f.values[k]).map(([k, label]) => {
                      const v = f.values[k];
                      return (
                        <tr key={k}>
                          <td className="font-medium">{label}</td>
                          <td className="num whitespace-nowrap text-right">{sig(v.value)} <span className="text-muted">{v.unit}</span></td>
                          <td><Prov p={v.provenance} /></td>
                          <td className="text-[12px] text-text-2">{v.basis} · {v.records} records</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {latest.as_is?.results?.length && latest.to_be?.results?.length && latest.as_is.runId === latest.to_be.runId ? (
                <ImpactComparison base={latest.as_is.results} alt={latest.to_be.results} at={latest.to_be.createdAt}
                  baseName={info.data?.scenarios.find((s) => s.key === "as_is")?.name ?? "AS IS"}
                  altName={info.data?.scenarios.find((s) => s.key === "to_be")?.name ?? "TO BE"} />
              ) : null}
              <div className="grid gap-4 xl:grid-cols-2">
                {(plan.data?.plans.length ? plan.data.plans : (info.data?.scenarios ?? []).map((s) => ({ scenario: s, overrides: null, kept: null } as Plan))).map((p) => {
                  const run = latest[p.scenario.key];
                  return (
                    <div key={p.scenario.key} className="rounded-2xl bg-surface-2 p-4">
                      <div className="flex items-start justify-between gap-2">
                        <div>
                          <div className="text-[13.5px] font-semibold">{p.scenario.name}</div>
                          <div className="mt-0.5 text-[12px] text-text-2">{p.scenario.about}</div>
                        </div>
                        <a className="btn btn-sm shrink-0" href={p.scenario.url} target="_blank" rel="noreferrer"><ExternalLink size={13} /> GRETA</a>
                      </div>
                      {p.error && <p className="mt-3 text-[12.5px] text-critical">The template could not be read: {p.error}</p>}
                      {!p.overrides && !p.error && <p className="mt-3 text-[12.5px] text-muted">Connect GRETA to see which parameters this project sets.</p>}
                      {p.overrides && (
                        <table className="table mt-3">
                          <thead><tr><th>Parameter</th><th className="text-right">Template</th><th className="text-right">ROADPASS</th><th>Source</th></tr></thead>
                          <tbody>
                            {p.overrides.map((o) => (
                              <tr key={o.name} title={o.basis}>
                                <td className="text-[12.5px]">{o.alias || o.name}</td>
                                <td className="num text-right text-muted">{o.label ? "—" : o.template}</td>
                                <td className="num text-right font-medium">{o.label ?? o.value}</td>
                                <td><Prov p={o.provenance} /></td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      )}
                      {p.kept && p.kept.length > 0 && <p className="mt-2 text-[11.5px] text-muted">Kept at GRETA's stored value (not in the records): {p.kept.map((k) => k.alias || k.parameterName).join(", ")}.</p>}
                      {run && (
                        <div className="mt-3 border-t border-[var(--line)] pt-3">
                          <div className="mb-1.5 text-[12px] font-semibold">Last assessment · {new Date(run.createdAt).toLocaleString()}</div>
                          {run.error ? <p className="text-[12.5px] text-critical">{run.error}</p> : (
                            <Headline results={run.results ?? []} />
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
              <p className="text-[12px] text-muted">GRETA's background datasets (electricity, heat) are those of its model. Parameters marked simulated come from demo or simulated records and must not be read as measured data.</p>
            </>
          )}
        </div>
      )}
    </Card>
  );
}

// Headline is the scenario's climate change result; the full set is in the comparison above.
function Headline({ results }: { results: Result[] }) {
  if (results.length === 0) return <p className="text-[12.5px] text-muted">GRETA returned no impact results.</p>;
  const cc = results.find((r) => r.name === "climate change") ?? results[0];
  const split = cc.phases?.map((p) => `${p.phase}: ${sig(p.value)} ${cc.unit}`).join("\n");
  return (
    <p className="flex justify-between gap-3 text-[12.5px]" title={split}>
      <span className="text-text-2">{cc.name || "Result"} · {results.length} indicators</span>
      <span className="num font-semibold">{sig(cc.value)} {cc.unit}</span>
    </p>
  );
}
