#!/usr/bin/env node
// Benchmarks the current /ipfs image path against nftcdn.io.
// Run with --help for usage. Key: env NFTCDN_KEY (base64 dashboard value), env NFTCDN_SUBDOMAIN.
// Never prints, logs or writes the key, a tk value or a signed URL; errors are reduced to a category.
import { randomInt } from 'node:crypto';
import http from 'node:http';
import https from 'node:https';
import { open, readFile, unlink } from 'node:fs/promises';
import { performance } from 'node:perf_hooks';
import { pathToFileURL } from 'node:url';
import { Gate } from './lib/gate.mjs';
import { nftcdnUrl, validCid, validFingerprint, validIpfsPath } from './lib/nftcdn.mjs';

const API_MAX_PER_MIN = 300;
const API_MAX_IN_FLIGHT = 8;
const MAX_CONCURRENCY = 64;
const SIZE_LIMIT = 25 * 1024 * 1024;
const META_LIMIT = 512 * 1024;
const NFT_VARIANTS = ['b', 'c', 'd', 'e', 'metadata'];
const USAGE = `usage: benchmark-nftcdn.mjs samples.json out.csv [--baseline-only] [--limit N] [--concurrency N<=${MAX_CONCURRENCY}]
       [--referer https://...|none] [--api URL] [--timeout MS] [--api-rpm N<=${API_MAX_PER_MIN}] [--seed N]
env: NFTCDN_KEY (base64 signing key), NFTCDN_SUBDOMAIN. Not needed with --baseline-only.
Latency statistics are computed over successful (2xx) requests only.`;

function parseArgs(argv) {
  const o = { sample: null, csv: null, baselineOnly: false, help: false, limit: Infinity, concurrency: 24, referer: 'https://aggro.pro/', api: 'https://api.aggro.pro', timeout: 30_000, apiRpm: API_MAX_PER_MIN, seed: null };
  const pos = [];
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => argv[++i];
    if (a === '--baseline-only') o.baselineOnly = true;
    else if (a === '--help' || a === '-h') o.help = true;
    else if (a === '--limit') o.limit = Number(next());
    else if (a === '--concurrency') o.concurrency = Number(next());
    else if (a === '--referer') o.referer = next();
    else if (a === '--api') o.api = String(next()).replace(/\/+$/, '');
    else if (a === '--timeout') o.timeout = Number(next());
    else if (a === '--seed') o.seed = Number(next());
    else if (a === '--api-rpm') o.apiRpm = Math.min(Number(next()), API_MAX_PER_MIN);
    else if (a.startsWith('--')) throw new Error(`unknown flag ${a.split('=')[0]}`);
    else pos.push(a);
  }
  if (o.help) return o;
  [o.sample, o.csv] = pos;
  if (!o.sample || !o.csv || pos.length > 2) throw new Error('missing or extra positional arguments (samples.json out.csv)');
  if (!(o.limit >= 1) || !(o.concurrency >= 1) || !(o.timeout >= 1000) || !(o.apiRpm >= 1)) throw new Error('invalid numeric flag');
  if (o.concurrency > MAX_CONCURRENCY) throw new Error(`--concurrency is capped at ${MAX_CONCURRENCY}`);
  if (o.seed !== null && !Number.isInteger(o.seed)) throw new Error('--seed must be an integer');
  if (o.referer === 'none' || o.referer === '') o.referer = '';
  else {
    let u;
    try { u = new URL(o.referer); } catch { throw new Error('--referer must be an https URL or "none"'); }
    if (u.protocol !== 'https:') throw new Error('--referer must be an https URL or "none"');
  }
  try { if (new URL(o.api).protocol !== 'https:' && !/^http:\/\/(localhost|127\.0\.0\.1)/.test(o.api)) throw 0; } catch { throw new Error('--api must be an https URL'); }
  return o;
}

export function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const LOCAL_HTTP = /^http:\/\/(localhost|127\.0\.0\.1)(:|\/|$)/;

/**
 * Transport on node:http(s) so each request reports whether it opened a connection and how long
 * DNS+TCP+TLS took. https everywhere; http only for localhost (used by --api in tests).
 * `ca` lets tests trust a local certificate. Returns { status, headers: {get}, body, conn }.
 */
export function createTransport({ ca } = {}) {
  const httpsAgent = new https.Agent({ keepAlive: true, maxSockets: Infinity, ...(ca ? { ca } : {}) });
  const httpAgent = new http.Agent({ keepAlive: true, maxSockets: Infinity });
  return (url, { headers, signal }) => new Promise((resolve, reject) => {
    const isHttp = String(url).startsWith('http:');
    if (isHttp && !LOCAL_HTTP.test(url)) { reject(new Error('plain http is only allowed for localhost')); return; }
    const t0 = performance.now();
    const conn = { newConn: false, connectMs: 0 };
    const lib = isHttp ? http : https;
    const req = lib.request(url, { method: 'GET', headers, agent: isHttp ? httpAgent : httpsAgent }, (res) => {
      resolve({
        status: res.statusCode ?? 0,
        headers: { get: (n) => { const v = res.headers[n.toLowerCase()]; return Array.isArray(v) ? v.join(', ') : (v ?? null); } },
        body: res,
        conn,
      });
    });
    req.on('socket', (sock) => {
      if (req.reusedSocket) return;
      conn.newConn = true;
      sock.once(isHttp ? 'connect' : 'secureConnect', () => { conn.connectMs = Math.round(performance.now() - t0); });
    });
    req.on('error', reject);
    signal.addEventListener('abort', () => req.destroy(new Error('aborted')), { once: true });
    req.end();
  });
}
export const httpsTransport = createTransport();

const REDIRECT_DRAIN_LIMIT = 64 * 1024;

// Reads a small redirect body so the keep-alive socket returns to the pool; destroys a large one.
async function drain(body) {
  if (!body) return;
  let n = 0;
  try {
    for await (const chunk of body) {
      n += chunk.length;
      if (n > REDIRECT_DRAIN_LIMIT) { body.destroy?.(); return; }
    }
  } catch { /* socket closed: nothing to reuse */ }
}

const pick = (h, n) => (h.get(n) ?? '').replace(/[\r\n"]/g, '').slice(0, 120);

export async function measure(transport, url, { referer, timeout, captureBody = false, followRedirects = true }) {
  const row = { status: 0, ttfb: '', total: '', bytes: 0, error: '', cacheControl: '', etag: '', age: '', contentType: '', cacheStatus: '', newConn: false, connectMs: 0, body: null };
  const ctl = new AbortController();
  let category = null;
  const timer = setTimeout(() => { category = 'timeout'; ctl.abort(); }, timeout);
  const t0 = performance.now();
  try {
    const headers = { accept: 'image/webp,image/*;q=0.8,*/*;q=0.5' };
    if (referer) headers.referer = referer;
    let res;
    let target = url;
    for (let hop = 0; hop < 4; hop++) {
      res = await transport(target, { headers, signal: ctl.signal });
      row.newConn ||= !!res.conn?.newConn;
      row.connectMs += res.conn?.connectMs ?? 0;
      const loc = followRedirects && [301, 302, 303, 307, 308].includes(res.status) ? res.headers.get('location') : null;
      if (!loc || hop === 3) break;
      const next = new URL(loc, target);
      if (next.protocol !== 'https:') break;
      await drain(res.body);
      target = next.href;
    }
    row.ttfb = Math.round(performance.now() - t0);
    row.status = res.status;
    row.cacheControl = pick(res.headers, 'cache-control');
    row.etag = pick(res.headers, 'etag');
    row.age = pick(res.headers, 'age');
    row.contentType = pick(res.headers, 'content-type');
    row.cacheStatus = pick(res.headers, 'cf-cache-status') || pick(res.headers, 'x-cache');
    const chunks = [];
    if (res.body) {
      for await (const chunk of res.body) {
        row.bytes += chunk.length;
        if (captureBody && row.bytes <= META_LIMIT) chunks.push(chunk);
        if (row.bytes > SIZE_LIMIT) { category = 'size-limit'; ctl.abort(); break; }
      }
    }
    row.total = Math.round(performance.now() - t0);
    if (captureBody && res.status === 200 && row.bytes <= META_LIMIT) row.body = Buffer.concat(chunks).toString('utf8');
    if (category) row.error = category;
    else if (res.status < 200 || res.status >= 300) row.error = 'status';
  } catch {
    // Never keep err.message or err.cause: they can embed the signed URL.
    row.error = category ?? 'network';
    if (row.ttfb !== '' && row.total === '') row.total = Math.round(performance.now() - t0);
  } finally {
    clearTimeout(timer);
  }
  return row;
}

async function runPool(items, concurrency, worker) {
  let next = 0;
  await Promise.all(Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    while (next < items.length) { const i = next++; await worker(items[i], i); }
  }));
}

export function percentile(sorted, p) {
  if (!sorted.length) return null;
  return sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1))];
}

// Normalises a metadata value to {cid, path}, or null when it is not an IPFS reference.
export function normaliseImage(value) {
  const raw = Array.isArray(value) ? value.filter((v) => typeof v === 'string').join('') : value;
  if (typeof raw !== 'string') return null;
  const m = raw.match(/^(?:ipfs:\/\/(?:ipfs\/)?|https?:\/\/[^/]+\/ipfs\/)([^/?#]+)(\/[^?#]*)?/i);
  if (!m) return null;
  return { cid: m[1], path: !m[2] || m[2] === '/' ? '' : m[2] };
}

/** First `image` field in a metadata document: {cid,path}, {nonIpfs:true}, or null when absent. */
export function extractMetadataImage(json) {
  const seen = new Set();
  const walk = (node, depth) => {
    if (!node || typeof node !== 'object' || depth > 6 || seen.has(node)) return undefined;
    seen.add(node);
    if (!Array.isArray(node) && 'image' in node) {
      const v = node.image;
      const hasValue = (typeof v === 'string' && v) || (Array.isArray(v) && v.some((x) => typeof x === 'string' && x));
      if (hasValue) return normaliseImage(v) ?? { nonIpfs: true };
    }
    for (const v of Object.values(node)) { const r = walk(v, depth + 1); if (r) return r; }
    return undefined;
  };
  return walk(json, 0) ?? null;
}

/** ours: {cid,path}|null, theirs: extractMetadataImage result. */
export function classifyParity(ours, theirs) {
  if (ours && theirs?.nonIpfs) return 'theirs-non-ipfs';
  if (ours && theirs) return ours.cid === theirs.cid && (ours.path ?? '') === theirs.path ? 'match' : 'mismatch';
  if (ours) return 'missing-theirs';
  if (theirs?.nonIpfs) return 'both-non-ipfs';
  if (theirs) return 'missing-ours';
  return 'both-missing';
}

const f1 = (v) => (v === null ? '-' : v);
const num = (v) => (v === '' || v === undefined ? null : Number(v));

function summarise(rows, keyFields, title) {
  const groups = new Map();
  for (const r of rows) {
    const k = keyFields.map((n) => r[n]).join('|');
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push(r);
  }
  const lines = [title, `${keyFields.join(' ')} n ok% newconn% | ttfb p50/p95 incl | ttfb p50/p95 excl | total p50/p95 incl | total p50/p95 excl | bytes_med`];
  for (const [k, g] of groups) {
    const ok = g.filter((r) => r.status >= 200 && r.status < 300 && !r.error);
    const col = (fn) => ok.map(fn).filter((v) => v !== null && !Number.isNaN(v)).sort((a, b) => a - b);
    const ttfb = col((r) => num(r.ttfb)), tot = col((r) => num(r.total));
    const ttfbX = col((r) => (num(r.ttfb) === null ? null : Math.max(0, num(r.ttfb) - r.connect_ms)));
    const totX = col((r) => (num(r.total) === null ? null : Math.max(0, num(r.total) - r.connect_ms)));
    const by = ok.map((r) => r.bytes).sort((a, b) => a - b);
    const pp = (s) => `${f1(percentile(s, 50))}/${f1(percentile(s, 95))}`;
    lines.push([...k.split('|'), g.length, ((ok.length / g.length) * 100).toFixed(1), ((g.filter((r) => r.new_conn).length / g.length) * 100).toFixed(0), '|', pp(ttfb), '|', pp(ttfbX), '|', pp(tot), '|', pp(totX), '|', f1(percentile(by, 50))].join(' '));
  }
  return lines;
}

const csvCell = (v) => (/[",\n]/.test(String(v)) ? `"${String(v).replace(/"/g, '""')}"` : String(v));
const CSV_COLS = ['sample_id', 'variant', 'pass', 'mode', 'fp_index', 'status', 'ttfb_ms', 'total_ms', 'bytes', 'error', 'new_conn', 'connect_ms', 'origin_warm', 'cache_control', 'etag', 'age', 'content_type', 'cache_status'];

function strictKey(b64) {
  const s = String(b64).trim().replace(/=+$/, '');
  if (!s || /[^A-Za-z0-9+/]/.test(s)) return null;
  const padded = s + '='.repeat((4 - (s.length % 4)) % 4);
  const bytes = Buffer.from(padded, 'base64');
  if (bytes.toString('base64') !== padded || bytes.length !== 32) return null;
  return bytes;
}

export async function run({ argv, env = process.env, transport = httpsTransport, stdout = process.stdout, stderr = process.stderr }) {
  let o;
  try { o = parseArgs(argv); } catch (e) { stderr.write(`error: ${e.message}\n${USAGE}\n`); return 2; }
  if (o.help) { stdout.write(USAGE + '\n'); return 0; }
  const variants = o.baselineOnly ? ['a'] : ['a', ...NFT_VARIANTS];
  let keyBytes = null, subdomain = null;
  if (!o.baselineOnly) {
    const missing = ['NFTCDN_KEY', 'NFTCDN_SUBDOMAIN'].filter((n) => !env[n]);
    if (missing.length) { stderr.write(`error: nftcdn variants need env ${missing.join(' and ')} (or pass --baseline-only)\n`); return 2; }
    keyBytes = strictKey(env.NFTCDN_KEY);
    if (!keyBytes) { stderr.write('error: NFTCDN_KEY must be strict base64 decoding to 32 bytes\n'); return 2; }
    if (!/^[a-z0-9-]{1,63}$/.test(env.NFTCDN_SUBDOMAIN)) { stderr.write('error: NFTCDN_SUBDOMAIN must be a DNS label\n'); return 2; }
    subdomain = env.NFTCDN_SUBDOMAIN;
  }
  let sample;
  try { sample = JSON.parse(await readFile(o.sample, 'utf8')); } catch (e) { stderr.write(`error: cannot read sample file (${e?.code ?? 'invalid json'})\n`); return 2; }
  let csvHandle;
  try { csvHandle = await open(o.csv, 'wx'); } catch (e) { stderr.write(`error: cannot create csv (${e?.code ?? 'unknown'}${e?.code === 'EEXIST' ? ': file already exists, refusing to overwrite' : ''})\n`); return 2; }
  const abort = async (code, msg) => { await csvHandle.close(); await unlink(o.csv).catch(() => {}); stderr.write(msg); return code; };
  const assets = (sample.assets ?? []).slice(0, o.limit);
  if (!assets.length) return abort(2, 'error: sample has no assets\n');

  const seed = o.seed ?? randomInt(2 ** 32);
  const rand = mulberry32(seed);
  const apiHost = new URL(o.api).host;
  const apiGate = new Gate(API_MAX_IN_FLIGHT, Math.ceil(60_000 / o.apiRpm));
  const nftGate = new Gate(Infinity, 0);

  // Tasks hold no signed URL; it is built just in time. Variant order is shuffled per asset (seeded).
  const tasks = [];
  let skippedInvalid = 0;
  for (const a of assets) {
    const mine = [];
    const ipfsOk = a.image && validCid(a.image.cid) && validIpfsPath(a.image.path ?? '');
    if (a.image && !ipfsOk) skippedInvalid++;
    if (ipfsOk) mine.push('a');
    if (!o.baselineOnly && validFingerprint(a.fingerprint)) {
      mine.push('b', 'c', 'd', 'metadata');
      if (a.gif) mine.push('e');
    } else if (!o.baselineOnly) skippedInvalid++;
    for (let i = mine.length - 1; i > 0; i--) { const j = Math.floor(rand() * (i + 1)); [mine[i], mine[j]] = [mine[j], mine[i]]; }
    for (const variant of mine) tasks.push({ a, variant, fp: 0 });
  }
  const urlFor = (t) => {
    if (t.variant === 'a') return `${o.api}/ipfs/${t.a.image.cid}${t.a.image.path ?? ''}`;
    const fp = t.fp === 1 ? t.a.refFingerprint : t.a.fingerprint;
    const spec = { b: ['/image', { size: 256 }], c: ['/image', { size: 512 }], d: ['/image', {}], e: ['/preview', { size: 256 }], metadata: ['/metadata', {}] }[t.variant];
    return nftcdnUrl(subdomain, keyBytes, fp, spec[0], spec[1]);
  };
  const originSeen = new Map();
  const markOrigin = (t, ctx) => {
    if (!ctx || t.variant === 'a') return '';
    const k = `${ctx}|${t.a.id}`;
    const warm = originSeen.has(k);
    originSeen.set(k, true);
    return warm;
  };
  const issue = async (t, referer, { captureBody = false, ctx = null } = {}) => {
    const gate = t.variant === 'a' ? apiGate : nftGate;
    await gate.acquire();
    try {
      const originWarm = markOrigin(t, ctx);
      return { ...(await measure(transport, urlFor(t), { referer, timeout: o.timeout, captureBody, followRedirects: t.variant !== 'a' })), originWarm };
    } finally { gate.release(); }
  };

  if (!o.baselineOnly) {
    const first = assets.find((a) => validFingerprint(a.fingerprint));
    if (first) {
      const pre = await issue({ a: first, variant: 'b', fp: 0 }, o.referer, { ctx: 'sequential|cold' });
      if (pre.status === 403) return abort(3, 'error: preflight nftcdn request returned 403; check key, subdomain and referer allow-list\n');
    }
  }

  const rows = [];
  const metaImages = new Map();
  for (const [mode, conc] of [['sequential', 1], ['concurrent', o.concurrency]]) {
    for (const pass of ['cold', 'warm']) {
      await runPool(tasks, conc, async (t) => {
        const r = await issue(t, o.referer, { captureBody: t.variant === 'metadata', ctx: `${mode}|${pass}` });
        if (t.variant === 'metadata' && r.body !== null && !metaImages.has(t.a.id)) {
          try { metaImages.set(t.a.id, extractMetadataImage(JSON.parse(r.body))); } catch { /* unparseable metadata counts as missing-theirs */ }
        }
        rows.push({ sample_id: t.a.id, standard: t.a.standard ?? 'unknown', variant: t.variant, pass, mode, fp_index: t.fp, status: r.status, ttfb: r.ttfb, total: r.total, bytes: r.bytes, error: r.error, new_conn: r.newConn, connect_ms: r.connectMs, origin_warm: r.originWarm, cache_control: r.cacheControl, etag: r.etag, age: r.age, content_type: r.contentType, cache_status: r.cacheStatus });
      });
    }
  }

  const out = [];
  out.push('nftcdn benchmark');
  out.push(`assets=${assets.length} variants=${variants.join(',')} concurrency=${o.concurrency} timeout_ms=${o.timeout} seed=${seed}${skippedInvalid ? ` skipped_invalid=${skippedInvalid}` : ''}`);
  out.push(`api cap: <=${o.apiRpm} req/min (hard max ${API_MAX_PER_MIN}), <=${API_MAX_IN_FLIGHT} in flight, also in concurrent mode; host ${apiHost}`);
  out.push(`referer host=${o.referer ? new URL(o.referer).host : '(none)'}`);
  out.push('latency statistics are over successful (2xx) requests only; ms values; p95 is nearest-rank');
  out.push('connection method: node:https with a keep-alive agent. Per request, new_conn=true when the request opened a socket, connect_ms = request start to TLS handshake complete (DNS+TCP+TLS). "excl" subtracts connect_ms from TTFB and total.');
  out.push('order: variant order is shuffled per asset with the seed above and reused across passes; origin_warm=true marks an nftcdn request that started after another nftcdn request for the same asset in the same mode and pass (the origin or edge may already hold the asset).');
  out.push('note: the concurrent cold pass runs after the sequential passes, so edge caches may already be warm; in concurrent mode start order approximates request order');
  out.push('');
  out.push(...summarise(rows, ['variant', 'pass', 'mode'], 'by variant, pass and mode'), '');
  out.push(...summarise(rows.filter((r) => r.pass === 'cold' && r.variant !== 'a'), ['variant', 'mode', 'origin_warm'], 'cold pass split by origin_warm (nftcdn variants)'), '');
  out.push(...summarise(rows, ['variant', 'standard'], 'by variant and standard (all passes and modes)'), '');

  if (!o.baselineOnly) {
    const states = ['match', 'mismatch', 'missing-ours', 'missing-theirs', 'theirs-non-ipfs', 'both-non-ipfs', 'both-missing'];
    const parity = {};
    const mismatches = [];
    const missingOursReasons = {};
    for (const a of assets) {
      const state = classifyParity(a.image ?? null, metaImages.get(a.id) ?? null);
      const p = (parity[a.standard ?? 'unknown'] ??= Object.fromEntries(states.map((s) => [s, 0])));
      p[state]++;
      if (state === 'mismatch') mismatches.push(a.id);
      if (state === 'missing-ours') { const r = a.imageSkipReason ?? 'unknown'; missingOursReasons[r] = (missingOursReasons[r] ?? 0) + 1; }
    }
    out.push(`parity (standard ${states.join(' ')})`);
    for (const [std, p] of Object.entries(parity)) out.push(`${std} ${states.map((s) => p[s]).join(' ')}`);
    out.push(`missing-ours by skip reason: ${JSON.stringify(missingOursReasons)}`);
    out.push(`mismatching ids (max 20): ${mismatches.slice(0, 20).join(' ') || 'none'}`, '');

    const refs = [['https://aggro.pro/', 'aggro.pro'], ['https://www.aggro.pro/', 'www.aggro.pro'], [null, 'none']];
    out.push(`referer probe, variant b (sample_id ${refs.map((r) => r[1]).join(' ')})`);
    for (const a of assets.filter((x) => validFingerprint(x.fingerprint)).slice(0, 5)) {
      const statuses = [];
      for (const [ref] of refs) statuses.push((await issue({ a, variant: 'b', fp: 0 }, ref)).status);
      out.push(`${a.id} ${statuses.join(' ')}`);
    }
    out.push('');

    const c68 = assets.filter((a) => validFingerprint(a.fingerprint) && validFingerprint(a.refFingerprint));
    out.push('cip-68 probe, variant b (200 on: user-only reference-only both neither)');
    if (!c68.length) out.push('no cip-68 assets in sample');
    else {
      const tally = { user: 0, reference: 0, both: 0, neither: 0 };
      for (const a of c68) {
        const u = (await issue({ a, variant: 'b', fp: 0 }, o.referer)).status === 200;
        const r = (await issue({ a, variant: 'b', fp: 1 }, o.referer)).status === 200;
        tally[u && r ? 'both' : u ? 'user' : r ? 'reference' : 'neither']++;
      }
      out.push(`${tally.user} ${tally.reference} ${tally.both} ${tally.neither}`);
    }
    out.push('');
  }

  const csv = [CSV_COLS.join(','), ...rows.map((r) => [r.sample_id, r.variant, r.pass, r.mode, r.fp_index, r.status, r.ttfb, r.total, r.bytes, r.error, r.new_conn, r.connect_ms, r.origin_warm, r.cache_control, r.etag, r.age, r.content_type, r.cache_status].map(csvCell).join(','))].join('\n') + '\n';
  await csvHandle.writeFile(csv);
  await csvHandle.close();
  stdout.write(out.join('\n') + '\n');
  return 0;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  run({ argv: process.argv.slice(2) }).then((code) => { process.exitCode = code; }, (e) => { console.error(`error: ${e?.code ?? 'failed'}`); process.exitCode = 1; });
}
