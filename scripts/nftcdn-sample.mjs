#!/usr/bin/env node
// Builds a benchmark sample from the public Aggro API (GET only).
// Usage: node scripts/nftcdn-sample.mjs out.json [--top 18] [--recent 10] [--per 10] [--cip68 10]
//        [--scan 2000] [--policy <id> ...] [--unit <unit> ...] [--api https://api.aggro.pro]
// Requests to the API are paced at <=300/min and <=4 in flight.
// The output holds public metadata and fingerprints only. No keys, no signed URLs.
import { writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';
import { Gate } from './lib/gate.mjs';
import { cip14Fingerprint, cip68ReferenceUnit, validCid, validIpfsPath } from './lib/nftcdn.mjs';

const TIMEOUT_MS = 20_000;
const MAX_IN_FLIGHT = 4;
const MAX_PER_MIN = 300;
const CIP68_USER_PREFIX = '000de140';

export function parseIpfs(raw) {
  if (typeof raw !== 'string' || !raw) return { value: null, reason: 'empty' };
  let rest;
  if (/^ipfs:\/\//i.test(raw)) rest = raw.replace(/^ipfs:\/\/(ipfs\/)?/i, '');
  else if (/^https:\/\/gateway\.pinata\.cloud\/ipfs\//i.test(raw)) rest = raw.replace(/^https:\/\/gateway\.pinata\.cloud\/ipfs\//i, '');
  else if (/^data:/i.test(raw)) return { value: null, reason: 'data-uri' };
  else if (/^(ar|arweave):\/\//i.test(raw) || /^https?:\/\/(arweave\.net|[^/]*\.arweave\.net)\//i.test(raw)) return { value: null, reason: 'arweave' };
  else if (/^https?:\/\//i.test(raw)) return { value: null, reason: 'https' };
  else return { value: null, reason: 'unsupported-scheme' };
  rest = rest.split(/[?#]/)[0];
  const slash = rest.indexOf('/');
  const cid = slash === -1 ? rest : rest.slice(0, slash);
  const path = slash === -1 ? '' : rest.slice(slash);
  if (!validCid(cid)) return { value: null, reason: 'bad-cid' };
  if (!validIpfsPath(path === '/' ? '' : path)) return { value: null, reason: 'bad-path' };
  return { value: { cid, path: path === '/' ? '' : path }, reason: null };
}

function mediaOf(listing) {
  const types = new Set();
  const md = listing.metadata ?? {};
  if (typeof md.mediaType === 'string') types.add(md.mediaType.toLowerCase());
  for (const f of Array.isArray(listing.files) ? listing.files : []) {
    const m = f?.mime ?? f?.mediaType; // the API emits `mime`; accept `mediaType` too
    if (typeof m === 'string') types.add(m.toLowerCase());
  }
  return [...types];
}

function srcOf(f) { return typeof f?.src === 'string' ? f.src : Array.isArray(f?.src) ? f.src.join('') : null; }

/** Returns null for listings without a usable unit or with an invalid hex asset name. */
export function projectAsset(listing, collection, index) {
  const asset = listing.asset ?? {};
  if (typeof asset.unit !== 'string' || !/^[0-9a-fA-F]{56,}$/.test(asset.unit) || asset.unit.length % 2) return null;
  const nameHex = String(asset.assetName ?? asset.unit.slice(56));
  if (nameHex.length % 2 || /[^0-9a-fA-F]/.test(nameHex) || nameHex.length > 64) return null;
  const files = (Array.isArray(listing.files) ? listing.files : []).filter((f) => srcOf(f));
  const image = typeof listing.image === 'string' && listing.image ? listing.image : null;
  const filesOnly = !image && files.length > 0;
  const source = image ?? (filesOnly ? (files.find((f) => /^image\//i.test(f.mime ?? f.mediaType ?? ''))?.src ?? srcOf(files[0])) : null);
  const parsed = source ? parseIpfs(source) : { value: null, reason: 'no-image' };
  const mediaTypes = mediaOf(listing);
  const srcs = [image, ...files.map(srcOf)].filter(Boolean);
  const extGif = srcs.some((s) => /\.gif($|[?#])/i.test(s));
  const extSvg = srcs.some((s) => /\.svg($|[?#])/i.test(s));
  const unit = String(asset.unit ?? '').toLowerCase();
  const policyId = unit.slice(0, 56);
  const assetNameHex = String(asset.assetName ?? unit.slice(56)).toLowerCase();
  const isCip68 = assetNameHex.startsWith(CIP68_USER_PREFIX);
  const refUnit = isCip68 ? cip68ReferenceUnit(unit) : null;
  return {
    id: `a${String(index).padStart(4, '0')}`,
    policyId,
    assetNameHex,
    unit,
    standard: collection.metadataStandard ?? 'unknown',
    image: parsed.value,
    imageSkipReason: parsed.value ? null : parsed.reason,
    mediaTypes,
    gif: extGif || mediaTypes.some((m) => m.includes('gif')),
    svg: extSvg || mediaTypes.some((m) => m.includes('svg')),
    filesOnly,
    fingerprint: cip14Fingerprint(policyId, assetNameHex),
    refFingerprint: refUnit ? cip14Fingerprint(policyId, refUnit.slice(56)) : null,
  };
}

const USAGE = 'usage: nftcdn-sample.mjs out.json [--top N] [--recent N] [--per N] [--cip68 N] [--scan N] [--policy ID ...] [--unit UNIT ...] [--api URL]';

function parseArgs(argv) {
  const o = { out: null, top: 18, recent: 10, per: 10, cip68: 10, scan: 2000, policies: [], units: [], api: 'https://api.aggro.pro' };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => argv[++i];
    if (a === '--policy') o.policies.push(next());
    else if (a === '--top') o.top = Number(next());
    else if (a === '--recent') o.recent = Number(next());
    else if (a === '--unit') o.units.push(next());
    else if (a === '--per') o.per = Number(next());
    else if (a === '--cip68') o.cip68 = Number(next());
    else if (a === '--help' || a === '-h') o.help = true;
    else if (a === '--scan') o.scan = Number(next());
    else if (a === '--api') o.api = next().replace(/\/+$/, '');
    else if (a.startsWith('--')) throw new Error(`unknown flag ${a.split('=')[0]}`);
    else if (!o.out) o.out = a;
    else throw new Error('only one output path allowed');
  }
  if (o.help) return o;
  if (!o.out) throw new Error(USAGE);
  for (const k of ['top', 'recent', 'per', 'cip68', 'scan']) if (!Number.isInteger(o[k]) || o[k] < 0) throw new Error(`--${k} must be a non-negative integer`);
  for (const p of o.policies) if (!/^[0-9a-f]{56}$/i.test(p ?? '')) throw new Error('--policy must be a 56-char hex policy id');
  for (const u of o.units) if (!/^[0-9a-f]{56}([0-9a-f]{2})*$/i.test(u ?? '') || u.length > 120) throw new Error('--unit must be hex: 56-char policy id plus asset name');
  return o;
}

const gate = new Gate(MAX_IN_FLIGHT, Math.ceil(60_000 / MAX_PER_MIN));

async function getJson(url) {
  for (let attempt = 0; attempt < 2; attempt++) {
    await gate.acquire();
    try {
      const res = await fetch(url, { method: 'GET', headers: { accept: 'application/json' }, signal: AbortSignal.timeout(TIMEOUT_MS) });
      if (!res.ok) throw new Error(`status ${res.status}`);
      return await res.json();
    } catch (err) {
      if (attempt === 1) throw err;
    } finally {
      gate.release();
    }
  }
}

async function pool(items, worker) {
  const results = new Array(items.length);
  let next = 0;
  await Promise.all(Array.from({ length: Math.min(MAX_IN_FLIGHT, items.length) }, async () => {
    while (next < items.length) {
      const i = next++;
      try { results[i] = await worker(items[i], i); } catch { results[i] = null; }
    }
  }));
  return results;
}

export async function run(argv, stderr = process.stderr) {
  const o = parseArgs(argv);
  if (o.help) { stderr.write(USAGE + '\n'); return null; }
  const pages = Math.ceil(o.scan / 200);
  const pageResults = await pool(Array.from({ length: pages }, (_, i) => i * 200), (offset) => getJson(`${o.api}/collections?sort=volume&dir=desc&limit=200&offset=${offset}`));
  const scanned = pageResults.flat().filter(Boolean);
  const byPolicy = new Map();
  for (const c of scanned) if (c?.policyId && !byPolicy.has(c.policyId)) byPolicy.set(c.policyId, c);

  const chosen = new Map(); // policyId -> category
  const add = (c, cat) => { if (!chosen.has(c.policyId)) chosen.set(c.policyId, cat); };
  for (const c of scanned.slice(0, o.top)) add(c, 'top-volume');
  for (const c of scanned.filter((x) => x.metadataStandard === 'cip-68').slice(0, o.cip68)) add(c, 'cip-68');
  const recent = [...byPolicy.values()].filter((c) => c.lastMintAt).sort((a, b) => String(b.lastMintAt).localeCompare(String(a.lastMintAt)));
  let n = 0;
  for (const c of recent) { if (n >= o.recent) break; if (!chosen.has(c.policyId)) { add(c, 'recent'); n++; } }
  for (const p of o.policies) if (!chosen.has(p.toLowerCase())) chosen.set(p.toLowerCase(), 'manual');

  const entries = [...chosen.entries()];
  const desks = await pool(entries, ([policy]) => getJson(`${o.api}/collections/cardano/${policy}/desk?limit=${o.per}&offset=0`));
  const assets = [];
  const collections = [];
  const seenUnits = new Set();
  let duplicates = 0, invalid = 0;
  entries.forEach(([policy, category], i) => {
    const desk = desks[i];
    if (!desk) { stderr.write(`collection ${policy.slice(0, 8)} skipped: fetch failed\n`); return; }
    const collection = { ...(byPolicy.get(policy) ?? {}), ...(desk.collection ?? {}), policyId: policy };
    const listings = Array.isArray(desk.listings) ? desk.listings.slice(0, o.per) : [];
    collections.push({ policyId: policy, title: collection.title ?? null, standard: collection.metadataStandard ?? 'unknown', category, assets: listings.length });
    for (const l of listings) {
      const unit = String(l?.asset?.unit ?? '').toLowerCase();
      if (unit && seenUnits.has(unit)) { duplicates++; continue; }
      const a = projectAsset(l, collection, assets.length + 1);
      if (!a) { invalid++; continue; }
      seenUnits.add(unit);
      assets.push(a);
    }
  });

  // Units outside our catalogue (for example CIP-68): look them up, else add a minimal entry.
  let notInCatalogue = 0;
  for (const raw of o.units) {
    const unit = raw.toLowerCase();
    if (seenUnits.has(unit)) { duplicates++; continue; }
    let listing = null, collection = {};
    try {
      const res = await getJson(`${o.api}/assets/cardano/${unit}`);
      listing = (res?.catalog?.listings ?? []).find((l) => String(l?.asset?.unit ?? '').toLowerCase() === unit) ?? null;
      collection = res?.catalog?.collections?.[0] ?? {};
    } catch { /* 404 or failure: treat as not in catalogue */ }
    let a;
    if (listing) a = projectAsset(listing, collection, assets.length + 1);
    else {
      a = projectAsset({ asset: { unit, policyId: unit.slice(0, 56), assetName: unit.slice(56) } }, { metadataStandard: unit.slice(56, 64) === CIP68_USER_PREFIX ? 'cip-68' : 'unknown' }, assets.length + 1);
      if (a) { a.imageSkipReason = 'not-in-catalogue'; notInCatalogue++; }
    }
    if (!a) { invalid++; continue; }
    seenUnits.add(unit);
    assets.push(a);
  }

  const count = (fn) => assets.filter(fn).length;
  const byStandard = {};
  for (const a of assets) byStandard[a.standard] = (byStandard[a.standard] ?? 0) + 1;
  const summary = {
    assets: assets.length,
    collections: collections.length,
    collectionsByCategory: collections.reduce((m, c) => ((m[c.category] = (m[c.category] ?? 0) + 1), m), {}),
    byStandard,
    collectionsByStandard: collections.reduce((m, c) => ((m[c.standard] = (m[c.standard] ?? 0) + 1), m), {}),
    gifByStandard: assets.filter((a) => a.gif).reduce((m, a) => ((m[a.standard] = (m[a.standard] ?? 0) + 1), m), {}),
    svgByStandard: assets.filter((a) => a.svg).reduce((m, a) => ((m[a.standard] = (m[a.standard] ?? 0) + 1), m), {}),
    manualUnits: o.units.length,
    notInCatalogue,
    cip68Assets: count((a) => a.refFingerprint),
    duplicatesSkipped: duplicates,
    invalidSkipped: invalid,
    gif: count((a) => a.gif),
    svg: count((a) => a.svg),
    filesOnly: count((a) => a.filesOnly),
    nonIpfs: count((a) => !a.image),
    nonIpfsReasons: assets.filter((a) => !a.image).reduce((m, a) => ((m[a.imageSkipReason] = (m[a.imageSkipReason] ?? 0) + 1), m), {}),
    cip68Collections: collections.filter((c) => c.standard === 'cip-68').length,
    collectionsScanned: byPolicy.size,
  };
  await writeFile(o.out, JSON.stringify({ generatedAt: new Date().toISOString(), summary, collections, assets }, null, 2) + '\n');
  stderr.write(`Sample coverage\n${JSON.stringify(summary, null, 2)}\n`);
  if (summary.assets < 200 || summary.collections < 20) stderr.write('warning: below the 200 assets / 20 collections target; add --policy ids\n');
  if (!summary.cip68Collections) stderr.write('warning: no cip-68 collection found in the scanned catalogue; add --policy ids\n');
  return summary;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  run(process.argv.slice(2)).catch((err) => { console.error(`error: ${err?.code ?? err?.message ?? 'failed'}`); process.exitCode = 1; });
}
