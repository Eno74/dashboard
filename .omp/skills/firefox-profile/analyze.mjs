// Summarizes a Firefox Profiler export (.json or .json.gz) for animation and jank work.
// Usage: node analyze.mjs <profile> [--thread N] [--from S --to S] [--bucket MS]
// Times (S) are seconds since the first sample of the chosen thread.
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';

const args = process.argv.slice(2);
const file = args.find((a) => !a.startsWith('--') && !/^\d/.test(a));
const opt = (name) => {
  const i = args.indexOf(`--${name}`);
  return i === -1 ? undefined : Number(args[i + 1]);
};
if (!file) {
  console.error('usage: node analyze.mjs <profile.json[.gz]> [--thread N] [--from S --to S] [--bucket MS]');
  process.exit(2);
}

const raw = readFileSync(file);
const P = JSON.parse((raw[0] === 0x1f && raw[1] === 0x8b ? gunzipSync(raw) : raw).toString());
const shared = P.shared ?? {};
const tables = (t) => ({
  S: shared.stringArray ?? t.stringArray ?? t.stringTable,
  stack: shared.stackTable ?? t.stackTable,
  frame: shared.frameTable ?? t.frameTable,
  func: shared.funcTable ?? t.funcTable,
});
const len = (table) => table?.length ?? table?.time?.length ?? table?.name?.length ?? 0;

// ---- threads ----
console.log(`profile v${P.meta.preprocessedProfileVersion ?? P.meta.version}, interval ${P.meta.interval}ms`);
P.threads.forEach((t, i) => {
  console.log(`  [${i}] ${t.name} ${t.processType ?? ''} ${t.processName ?? ''} samples=${len(t.samples)} markers=${len(t.markers)}`);
});

// Default: the content-process main thread with the most markers (usually the page tab).
const contentThreads = P.threads
  .map((t, i) => ({ t, i }))
  .filter(({ t }) => t.name === 'GeckoMain' && t.processType === 'tab');
const chosen =
  opt('thread') ?? contentThreads.sort((a, b) => len(b.t.markers) - len(a.t.markers))[0]?.i ?? 0;
const T = P.threads[chosen];
const t0 = T.samples.time[0];
const sec = (ms) => ((ms - t0) / 1000).toFixed(2);
console.log(`\nthread [${chosen}] ${T.name} ${T.processName ?? ''} (t=0 at its first sample)`);

// ---- markers on the chosen thread ----
function markerStats(t, top = 15) {
  const { S } = tables(t);
  const m = t.markers;
  const stats = {};
  for (let i = 0; i < len(m); i++) {
    const end = m.endTime[i];
    if (end == null) continue;
    const d = end - m.startTime[i];
    if (d < 0 || d > 60_000) continue; // open-ended markers
    const o = (stats[S[m.name[i]]] ??= { n: 0, sum: 0, max: 0, over16: 0 });
    o.n++;
    o.sum += d;
    o.max = Math.max(o.max, d);
    if (d > 16) o.over16++;
  }
  return Object.entries(stats)
    .sort((a, b) => b[1].sum - a[1].sum)
    .slice(0, top)
    .map(([k, v]) => `  ${k}: n=${v.n} sum=${v.sum.toFixed(0)}ms max=${v.max.toFixed(1)}ms >16ms=${v.over16}`)
    .join('\n');
}
console.log(`\n== markers (by total duration)\n${markerStats(T)}`);

// CSS animations/transitions that did not run on the compositor repaint every frame.
{
  const { S } = tables(T);
  const m = T.markers;
  const offMain = new Map();
  for (let i = 0; i < len(m); i++) {
    const d = m.data[i];
    if (!d || (d.type !== 'CSSTransition' && d.type !== 'CSSAnimation')) continue;
    const key = `${d.type} ${d.Name ?? d.property ?? d.properties} on ${(d.Target ?? '').replace(/@\w+/, '')} compositor=${d.oncompositor}`;
    const o = offMain.get(key) ?? { n: 0, at: sec(m.startTime[i]) };
    o.n++;
    offMain.set(key, o);
  }
  if (offMain.size) {
    console.log('\n== CSS animations/transitions (compositor=false repaints each frame)');
    for (const [k, v] of offMain) console.log(`  ${k} x${v.n} first@${v.at}s`);
  }
}

// ---- frame latency from the compositor ----
const compositor = P.threads.find((t) => t.name === 'Compositor');
if (compositor) {
  const { S } = tables(compositor);
  const m = compositor.markers;
  const frames = [];
  for (let i = 0; i < len(m); i++) {
    if (S[m.name[i]] === 'CONTENT_FRAME_TIME' && m.endTime[i] != null) {
      frames.push([sec(m.startTime[i]), m.endTime[i] - m.startTime[i]]);
    }
  }
  const slow = frames.filter(([, d]) => d > 33);
  console.log(`\n== CONTENT_FRAME_TIME: ${frames.length} frames, >33ms: ${slow.length}`);
  console.log(`  slow: ${slow.slice(0, 40).map(([s, d]) => `${s}s:${d.toFixed(0)}`).join(' ')}`);
}

// ---- CPU per bucket ----
const bucket = opt('bucket') ?? 250;
const cpuThreads = [chosen, ...['Renderer', 'Compositor'].map((n) => P.threads.findIndex((t) => t.name === n))].filter(
  (i) => i >= 0,
);
const units = P.meta.sampleUnits?.threadCPUDelta ?? '?';
const buckets = cpuThreads.map((ti) => {
  const s = P.threads[ti].samples;
  const b = {};
  for (let i = 0; i < len(s); i++) {
    const k = Math.floor((s.time[i] - t0) / bucket);
    b[k] = (b[k] ?? 0) + (s.threadCPUDelta?.[i] ?? 0);
  }
  return b;
});
const toMs = (v) => (units === 'ns' ? v / 1e6 : units === 'µs' ? v / 1e3 : v);
const keys = [...new Set(buckets.flatMap((b) => Object.keys(b).map(Number)))].sort((a, b) => a - b);
console.log(
  `\n== CPU ms per ${bucket}ms bucket: ${cpuThreads.map((i) => `${P.threads[i].name}[${i}]`).join(' / ')}`,
);
for (const k of keys) {
  const row = buckets.map((b) => toMs(b[k] ?? 0));
  if (row.some((v) => v > bucket * 0.1)) {
    console.log(`  ${((k * bucket) / 1000).toFixed(2)}s  ${row.map((v) => v.toFixed(0).padStart(5)).join(' ')}`);
  }
}

// ---- hot functions (inclusive) in a window ----
const from = opt('from');
const to = opt('to');
if (from !== undefined && to !== undefined) {
  for (const ti of cpuThreads) {
    const t = P.threads[ti];
    const { S, stack, frame, func } = tables(t);
    const prefix = stack.prefix
      ? (st) => stack.prefix[st]
      : (st) => (stack.prefixOffset[st] === 0 ? null : st - stack.prefixOffset[st]);
    const s = t.samples;
    const incl = {};
    let total = 0;
    for (let i = 0; i < len(s); i++) {
      const at = (s.time[i] - t0) / 1000;
      if (at < from || at >= to) continue;
      const w = s.threadCPUDelta?.[i] ?? 1;
      total += w;
      const seen = new Set();
      for (let st = s.stack[i]; st != null; st = prefix(st)) {
        const name = S[func.name[frame.func[stack.frame[st]]]];
        if (seen.has(name)) continue;
        seen.add(name);
        incl[name] = (incl[name] ?? 0) + w;
      }
    }
    console.log(`\n== hot functions ${from}-${to}s ${t.name}[${ti}] total ${toMs(total).toFixed(0)}ms`);
    for (const [k, v] of Object.entries(incl)
      .sort((a, b) => b[1] - a[1])
      .slice(0, 25)) {
      console.log(`  ${toMs(v).toFixed(0).padStart(5)}ms ${k.slice(0, 110)}`);
    }
  }
}
