import { useMemo, useState } from "react";
import { BarChart3, Radar as RadarIcon, Table2 } from "lucide-react";

export interface ImpactResult { name: string; value: number; unit: string; phases?: { phase: string; value: number }[] }

interface Row { name: string; unit: string; base: number; alt: number; pct: number | null }

const BASE = "var(--s3)";
const ALT = "var(--s7)";

function sig(v: number) {
  if (v === 0) return "0";
  const a = Math.abs(v);
  if (a < 1e-3 || a >= 1e6) return v.toExponential(2);
  return Number(v.toPrecision(4)).toLocaleString(undefined, { maximumFractionDigits: 6 });
}
const pctText = (p: number) => (p > 0 ? "+" : "") + p.toFixed(1) + " %";

// ImpactComparison sets one GRETA run's TO BE impacts against its AS IS
// baseline: per-indicator change (Delta), the profile (Radar) and the numbers (Table).
export function ImpactComparison({ base, alt, baseName, altName, at }: { base: ImpactResult[]; alt: ImpactResult[]; baseName: string; altName: string; at: string }) {
  const [view, setView] = useState<"delta" | "radar" | "table">("delta");
  const rows = useMemo<Row[]>(() => {
    const byKey = new Map(alt.map((r) => [r.name + "|" + r.unit, r]));
    return base.flatMap((b) => {
      const a = byKey.get(b.name + "|" + b.unit);
      if (!a) return [];
      return [{ name: b.name, unit: b.unit, base: b.value, alt: a.value, pct: b.value !== 0 ? ((a.value - b.value) / Math.abs(b.value)) * 100 : null }];
    });
  }, [base, alt]);
  if (!rows.length) return null;
  const cc = rows.find((r) => r.name === "climate change");
  const better = rows.filter((r) => r.pct !== null && r.pct < 0).length;

  return (
    <section aria-label="Impact comparison" className="rounded-xl border border-[var(--line)] p-4">
      <div className="mb-3 flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="text-[13px] font-semibold">Impact comparison · per tonne of mix</div>
          <div className="text-[11.5px] text-muted">GRETA run of {new Date(at).toLocaleString()} · {rows.length} indicators · TO BE lower on {better} of {rows.length}</div>
        </div>
        <div className="flex rounded-lg border border-[var(--line)] p-0.5 text-[12px]" role="tablist">
          {([["delta", "Delta", BarChart3], ["radar", "Radar", RadarIcon], ["table", "Table", Table2]] as const).map(([k, label, Icon]) => (
            <button key={k} role="tab" aria-selected={view === k} onClick={() => setView(k)}
              className={"flex items-center gap-1.5 rounded-md px-2.5 py-1 " + (view === k ? "bg-[var(--surface-2)] font-medium" : "text-text-2")}>
              <Icon size={13} />{label}
            </button>
          ))}
        </div>
      </div>

      {cc && (
        <div className="mb-4 grid gap-3 sm:grid-cols-3">
          <Stat label={`Climate change · ${baseName}`} value={`${sig(cc.base)} ${cc.unit}`} dot={BASE} />
          <Stat label={`Climate change · ${altName}`} value={`${sig(cc.alt)} ${cc.unit}`} dot={ALT} />
          <Stat label="Difference" value={`${sig(cc.alt - cc.base)} ${cc.unit}`} note={cc.pct !== null ? pctText(cc.pct) : undefined} good={cc.alt < cc.base} />
        </div>
      )}

      <div className="mb-2 flex flex-wrap gap-4 text-[11.5px] text-text-2">
        <span className="flex items-center gap-1.5"><i className="inline-block size-2 rounded-full" style={{ background: BASE }} />{baseName} <span className="chip">baseline</span></span>
        <span className="flex items-center gap-1.5"><i className="inline-block size-2 rounded-full" style={{ background: ALT }} />{altName}</span>
      </div>

      {view === "delta" && <Delta rows={rows} />}
      {view === "radar" && <RadarChart rows={rows} baseName={baseName} altName={altName} />}
      {view === "table" && <CompareTable rows={rows} baseName={baseName} altName={altName} />}
    </section>
  );
}

function Stat({ label, value, note, dot, good }: { label: string; value: string; note?: string; dot?: string; good?: boolean }) {
  return (
    <div className="rounded-lg bg-[var(--surface-2)] px-3 py-2">
      <div className="flex items-center gap-1.5 text-[11.5px] text-text-2">{dot && <i className="inline-block size-2 rounded-full" style={{ background: dot }} />}{label}</div>
      <div className="num text-[17px] font-semibold">{value}</div>
      {note && <span className={"chip " + (good ? "chip-good" : "chip-critical")}>{note}</span>}
    </div>
  );
}

// Delta: change of TO BE against the baseline, per indicator, on a symmetric axis.
function Delta({ rows }: { rows: Row[] }) {
  const max = Math.max(5, ...rows.map((r) => Math.abs(r.pct ?? 0)));
  const step = max > 40 ? 20 : max > 10 ? 10 : 5; // five ticks: −2·step … +2·step
  const lim = Math.ceil(max / step) * step;
  const ticks: number[] = [];
  for (let t = -lim; t <= lim; t += step) ticks.push(t);
  const x = (p: number) => 50 + (p / lim) * 50;
  return (
    <div className="text-[11.5px]">
      <div className="grid grid-cols-[minmax(120px,240px)_1fr_64px] gap-x-3">
        <div />
        <div className="relative h-5">
          {ticks.map((t) => (
            <span key={t} className={"num absolute -translate-x-1/2 " + (t < 0 ? "text-good" : t > 0 ? "text-critical" : "text-text-2")} style={{ left: x(t) + "%" }}>
              {t > 0 ? "+" : ""}{t}%
            </span>
          ))}
        </div>
        <div />
        {rows.map((r) => (
          <div key={r.name + r.unit} className="contents">
            <div className="truncate py-1 text-right text-text-2" title={r.name}>{r.name}</div>
            <div className="relative py-1" title={r.pct === null ? "baseline is zero" : pctText(r.pct)}>
              {ticks.map((t) => <span key={t} className="absolute inset-y-0 border-l border-dashed border-[var(--line)]" style={{ left: x(t) + "%" }} />)}
              <span className="absolute inset-y-0 border-l border-[var(--text-2)]" style={{ left: "50%" }} />
              {r.pct !== null && (
                <span className="absolute top-1/2 h-2.5 -translate-y-1/2 rounded-full"
                  style={{ background: r.pct <= 0 ? "var(--good)" : "var(--critical)", left: x(Math.min(0, r.pct)) + "%", width: Math.max(0.6, Math.abs(r.pct) / lim * 50) + "%" }} />
              )}
            </div>
            <div className={"num py-1 text-right " + (r.pct === null ? "text-muted" : r.pct <= 0 ? "text-good" : "text-critical")}>{r.pct === null ? "—" : pctText(r.pct)}</div>
          </div>
        ))}
      </div>
      <div className="mt-2 text-center text-[11.5px]"><span className="text-good">◀ Better than baseline</span> <span className="ml-3 text-critical">Worse than baseline ▶</span></div>
    </div>
  );
}

// Radar: each indicator scaled to the larger of the two scenarios (= 100 %).
function RadarChart({ rows, baseName, altName }: { rows: Row[]; baseName: string; altName: string }) {
  const n = rows.length, c = 260, R = 150;
  const pt = (i: number, f: number) => {
    const a = -Math.PI / 2 + (2 * Math.PI * i) / n;
    return [c + Math.cos(a) * R * f, c + Math.sin(a) * R * f];
  };
  const scaled = rows.map((r) => {
    const m = Math.max(Math.abs(r.base), Math.abs(r.alt)) || 1;
    return [Math.abs(r.base) / m, Math.abs(r.alt) / m];
  });
  const poly = (k: 0 | 1) => scaled.map((s, i) => pt(i, s[k]).join(",")).join(" ");
  return (
    <svg viewBox="-150 20 820 480" className="mx-auto block w-full max-w-[760px]" role="img" aria-label={`Radar of ${baseName} and ${altName}, each indicator scaled to the larger value`}>
      {[0.2, 0.4, 0.6, 0.8, 1].map((f) => (
        <g key={f}>
          <polygon points={rows.map((_, i) => pt(i, f).join(",")).join(" ")} fill="none" stroke="var(--line)" />
          <text x={c + 3} y={c - R * f + 10} fontSize="9" fill="var(--muted)">{f * 100}%</text>
        </g>
      ))}
      {rows.map((r, i) => {
        const [x2, y2] = pt(i, 1);
        const [lx, ly] = pt(i, 1.12);
        const anchor = Math.abs(lx - c) < 8 ? "middle" : lx > c ? "start" : "end";
        const label = r.name.length > 34 ? r.name.slice(0, 33) + "…" : r.name;
        return (
          <g key={r.name + r.unit}>
            <line x1={c} y1={c} x2={x2} y2={y2} stroke="var(--line)" />
            <text x={lx} y={ly} fontSize="9.5" textAnchor={anchor} dominantBaseline="middle" fill="var(--text-2)"><title>{r.name}</title>{label}</text>
          </g>
        );
      })}
      <polygon points={poly(0)} fill={BASE} fillOpacity="0.12" stroke={BASE} strokeWidth="2" />
      <polygon points={poly(1)} fill="none" stroke={ALT} strokeWidth="2" />
    </svg>
  );
}

function CompareTable({ rows, baseName, altName }: { rows: Row[]; baseName: string; altName: string }) {
  return (
    <div className="max-h-[460px] overflow-auto">
      <table className="table">
        <thead><tr><th>Indicator</th><th className="text-right">{baseName} (baseline)</th><th className="text-right">{altName}</th><th className="text-right">Change</th><th>Unit</th></tr></thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.name + r.unit}>
              <td>{r.name}</td>
              <td className="num text-right">{sig(r.base)}</td>
              <td className="num text-right font-medium">{sig(r.alt)}</td>
              <td className="text-right">{r.pct === null ? <span className="text-muted">—</span> : <span className={"chip " + (r.pct <= 0 ? "chip-good" : "chip-critical")}>{pctText(r.pct)}</span>}</td>
              <td className="text-[12px] text-text-2">{r.unit}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
