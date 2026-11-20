import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { classifyParity, createTransport, extractMetadataImage, measure, mulberry32, percentile, run } from './benchmark-nftcdn.mjs';
import { Gate } from './lib/gate.mjs';
import { parseIpfs, projectAsset, run as runSampler } from './nftcdn-sample.mjs';
import { cip14Fingerprint, cip68ReferenceUnit, nftcdnUrl, validIpfsPath } from './lib/nftcdn.mjs';

// PUBLIC preprod sample key published by nftcdn in nftcdn_hmac.js. Not a secret.
const PUBLIC_SAMPLE_KEY_B64 = '7FoxfBgV2k+RSz6UUts3/fG1edG7oIGXxdtIVCdalaI=';
const PUBLIC_TOKEN = 'asset1cpfcfxay6s73xez8srvhf0pydtd9yqs8hyfawv';

// CIP-14 README test vectors.
const P1 = '7eae28af2208be856f7a119668ae52a49b73725e326dc16579dcc373';
const P2 = '1e349c9bdea19fd6c147626a5260bc44b71635f398b67c59881df209';
const VECTORS = [
  [P1, '', 'asset1rjklcrnsdzqp65wjgrg55sy9723kw09mlgvlc3'],
  ['7eae28af2208be856f7a119668ae52a49b73725e326dc16579dcc37e', '', 'asset1nl0puwxmhas8fawxp8nx4e2q3wekg969n2auw3'],
  [P2, '', 'asset1uyuxku60yqe57nusqzjx38aan3f2wq6s93f6ea'],
  [P1, '504154415445', 'asset13n25uv0yaf5kus35fm2k86cqy60z58d9xmde92'],
  [P2, '504154415445', 'asset1hv4p5tv2a837mzqrst04d0dcptdjmluqvdx9k3'],
  [P2, P1, 'asset1aqrdypg669jgazruv5ah07nuyqe0wxjhe2el6f'],
  [P1, P2, 'asset17jd78wukhtrnmjh3fngzasxm8rck0l2r4hhyyt'],
  [P1, '0'.repeat(64), 'asset1pkpwyknlvul7az0xx8czhl60pyel45rpje4z8w'],
];

test('CIP-14 official vectors', () => {
  for (const [policy, name, expected] of VECTORS) assert.equal(cip14Fingerprint(policy, name), expected);
});

// Expected output of the official nftcdn_hmac.js, run unmodified with the public preprod key.
test('nftcdnUrl is byte-identical to the official sample', () => {
  const key = Buffer.from(PUBLIC_SAMPLE_KEY_B64, 'base64');
  assert.equal(nftcdnUrl('preprod', key, PUBLIC_TOKEN, '/image'), `https://${PUBLIC_TOKEN}.preprod.nftcdn.io/image?tk=OfpHQCOgPhDzWcp0G23pYJYaCWpPIIiHCpSfWFWeAY4`);
  assert.equal(nftcdnUrl('preprod', key, PUBLIC_TOKEN, '/image', { size: 256 }), `https://${PUBLIC_TOKEN}.preprod.nftcdn.io/image?size=256&tk=4xd-EThHgOQemNPHmWI6L9Yj5T1Ssb2Jn-Uox3ucwM8`);
  assert.equal(nftcdnUrl('preprod', key, PUBLIC_TOKEN, '/metadata'), `https://${PUBLIC_TOKEN}.preprod.nftcdn.io/metadata?tk=roirWEeSFpwJ7ZXnJZgy8asU_e0e12t1qKmLGd_LfUk`);
});

test('nftcdnUrl does not mutate params', () => {
  const params = { size: 256 };
  nftcdnUrl('preprod', Buffer.from(PUBLIC_SAMPLE_KEY_B64, 'base64'), PUBLIC_TOKEN, '/image', params);
  assert.deepEqual(params, { size: 256 });
});

test('cip68ReferenceUnit maps 222 to 100 only', () => {
  const user = `${P1}000de140${'ab'.repeat(4)}`;
  assert.equal(cip68ReferenceUnit(user), `${P1}000643b0${'ab'.repeat(4)}`);
  assert.equal(cip68ReferenceUnit(`${P1}000643b0abcd`), null);
  assert.equal(cip68ReferenceUnit(`${P1}504154415445`), null);
  assert.equal(cip68ReferenceUnit(P1), null);
});

test('sampler parses ipfs inputs and flags non-ipfs', () => {
  const cid = 'QmUHdjHYQMVu33uHmsfYkeGnBJDPc8fQsaG6dRgZ6SY2Xr';
  assert.deepEqual(parseIpfs(`ipfs://${cid}/a%20b.png`).value, { cid, path: '/a%20b.png' });
  assert.deepEqual(parseIpfs(`https://gateway.pinata.cloud/ipfs/${cid}`).value, { cid, path: '' });
  assert.equal(parseIpfs('https://arweave.net/xyz').reason, 'arweave');
  assert.equal(parseIpfs('data:image/png;base64,AA').reason, 'data-uri');
  assert.equal(parseIpfs('https://example.com/a.png').reason, 'https');
  const asset = projectAsset({ asset: { unit: `${P1}${'41'}`, policyId: P1, assetName: '41' }, files: [{ src: `ipfs://${cid}`, mime: 'image/gif' }] }, { metadataStandard: 'cip-25' }, 1);
  assert.equal(asset.filesOnly, true);
  assert.equal(asset.gif, true);
  assert.equal(asset.fingerprint, cip14Fingerprint(P1, '41'));
});

function setup(assets) {
  const dir = mkdtempSync(join(tmpdir(), 'nftcdn-test-'));
  const sample = join(dir, 'samples.json');
  writeFileSync(sample, JSON.stringify({ assets }));
  return { dir, sample, csv: join(dir, 'out.csv') };
}
const asset = {
  id: 'a0001', policyId: P1, assetNameHex: '41', unit: `${P1}41`, standard: 'cip-25', gif: false,
  image: { cid: 'QmUHdjHYQMVu33uHmsfYkeGnBJDPc8fQsaG6dRgZ6SY2Xr', path: '' },
  fingerprint: cip14Fingerprint(P1, '41'), refFingerprint: null,
};
// Fake transport result: { status, headers, body (async iterable of Buffers), conn }.
const reply = (status, bytes = 10, headers = {}) => ({
  status,
  headers: { get: (n) => headers[n.toLowerCase()] ?? null },
  body: (async function* () { if (bytes) yield Buffer.alloc(bytes); })(),
  conn: { newConn: true, connectMs: 5 },
});
const sink = () => { let s = ''; return { write: (c) => { s += c; }, get text() { return s; } }; };

test('missing key exits cleanly without echoing env values', async () => {
  const t = setup([asset]);
  try {
    const stderr = sink(), stdout = sink();
    const code = await run({ argv: [t.sample, t.csv], env: { NFTCDN_SUBDOMAIN: 'secret-sub' }, transport: async () => { throw new Error('no network expected'); }, stdout, stderr });
    assert.equal(code, 2);
    assert.match(stderr.text, /NFTCDN_KEY/);
    assert.doesNotMatch(stderr.text + stdout.text, /secret-sub/);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('--baseline-only needs no key and only requests the api', async () => {
  const t = setup([asset]);
  try {
    const urls = [];
    const transport = async (url) => { urls.push(url); return reply(200, 10, { 'content-type': 'image/png' }); };
    const stdout = sink();
    const code = await run({ argv: [t.sample, t.csv, '--baseline-only', '--api-rpm', '300'], env: {}, transport, stdout, stderr: sink() });
    assert.equal(code, 0);
    assert.equal(urls.length, 4); // 2 modes x cold/warm
    assert.ok(urls.every((u) => u.startsWith('https://api.aggro.pro/ipfs/Qm')));
    assert.match(stdout.text, /300 req\/min/);
    assert.doesNotMatch(readFileSync(t.csv, 'utf8') + stdout.text, /https?:\/\//);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('failures are redacted: no key, tk or signed URL in any output', async () => {
  const t = setup([asset]);
  try {
    const transport = async (url) => {
      if (url.includes('nftcdn.io')) throw new Error(`boom ${url} key=${PUBLIC_SAMPLE_KEY_B64}`, { cause: new Error(`inner ${url}`) });
      return reply(500, 4);
    };
    const stdout = sink(), stderr = sink();
    const code = await run({ argv: [t.sample, t.csv, '--concurrency', '2'], env: { NFTCDN_KEY: PUBLIC_SAMPLE_KEY_B64, NFTCDN_SUBDOMAIN: 'preprod' }, transport, stdout, stderr });
    assert.equal(code, 0);
    const all = readFileSync(t.csv, 'utf8') + stdout.text + stderr.text;
    assert.doesNotMatch(all, /tk=|nftcdn\.io|https?:\/\//);
    assert.ok(!all.includes(PUBLIC_SAMPLE_KEY_B64) && !all.includes('7FoxfBgV2k'));
    assert.match(readFileSync(t.csv, 'utf8'), /network/);
    assert.match(readFileSync(t.csv, 'utf8'), /status/);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('Gate caps in-flight and spaces starts', async () => {
  const gate = new Gate(2, 30);
  let inFlight = 0, peak = 0;
  const starts = [];
  await Promise.all(Array.from({ length: 6 }, async () => {
    // Use the gate's own start time: the continuation after await can run late under load.
    starts.push(await gate.acquire());
    peak = Math.max(peak, ++inFlight);
    await new Promise((r) => setTimeout(r, 40));
    inFlight--;
    gate.release();
  }));
  assert.equal(peak, 2);
  starts.sort((a, b) => a - b);
  for (let i = 1; i < starts.length; i++) assert.ok(starts[i] - starts[i - 1] >= 25, 'starts are spaced');
});

test('percentile uses nearest rank', () => {
  assert.equal(percentile([], 50), null);
  assert.equal(percentile([7], 95), 7);
  const v = Array.from({ length: 100 }, (_, i) => i + 1);
  assert.equal(percentile(v, 50), 50);
  assert.equal(percentile(v, 95), 95);
  assert.equal(percentile([1, 2, 3, 4], 50), 2);
});

test('seeded PRNG is deterministic', () => {
  const a = mulberry32(42), b = mulberry32(42);
  assert.deepEqual([a(), a(), a()], [b(), b(), b()]);
});

test('extractMetadataImage and parity classification', () => {
  const cid = 'QmUHdjHYQMVu33uHmsfYkeGnBJDPc8fQsaG6dRgZ6SY2Xr';
  assert.deepEqual(extractMetadataImage({ metadata: { image: `ipfs://${cid}/x.png` } }), { cid, path: '/x.png' });
  assert.deepEqual(extractMetadataImage({ image: [`ipfs://${cid.slice(0, 20)}`, cid.slice(20)] }), { cid: cid.slice(0, 20) + cid.slice(20), path: '' });
  assert.deepEqual(extractMetadataImage({ image: 'https://example.com/a.png' }), { nonIpfs: true });
  assert.equal(extractMetadataImage({ name: 'x' }), null);
  const ours = { cid, path: '' };
  assert.equal(classifyParity(ours, { cid, path: '' }), 'match');
  assert.equal(classifyParity(ours, { cid: 'QmOther', path: '' }), 'mismatch');
  assert.equal(classifyParity(ours, null), 'missing-theirs');
  assert.equal(classifyParity(ours, { nonIpfs: true }), 'theirs-non-ipfs');
  assert.equal(classifyParity(null, { cid, path: '' }), 'missing-ours');
  assert.equal(classifyParity(null, { nonIpfs: true }), 'both-non-ipfs');
  assert.equal(classifyParity(null, null), 'both-missing');
});

test('measure aborts above 25 MiB with a size-limit category', async () => {
  const transport = async () => ({
    status: 200,
    headers: { get: () => null },
    body: (async function* () { for (let i = 0; i < 40; i++) yield Buffer.alloc(1024 * 1024); })(),
    conn: { newConn: false, connectMs: 0 },
  });
  const r = await measure(transport, 'https://x.example/', { timeout: 5000 });
  assert.equal(r.error, 'size-limit');
  assert.ok(r.bytes > 25 * 1024 * 1024 && r.bytes <= 27 * 1024 * 1024);
});

test('measure reports timeout and network errors without cause text', async () => {
  const secret = 'https://asset1abc.aggro.nftcdn.io/image?tk=SECRETTOKEN';
  const hang = (url, { signal }) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(new Error(`aborted ${url}`, { cause: new Error(url) }))));
  const t = await measure(hang, secret, { timeout: 30 });
  assert.equal(t.error, 'timeout');
  const n = await measure(async () => { throw new Error(secret, { cause: new Error(secret) }); }, secret, { timeout: 1000 });
  assert.equal(n.error, 'network');
  assert.ok(!JSON.stringify([t, n]).includes('SECRETTOKEN'));
});

test('measure records connection setup from the transport', async () => {
  const r = await measure(async () => reply(200, 5), 'https://x.example/', { timeout: 1000 });
  assert.equal(r.newConn, true);
  assert.equal(r.connectMs, 5);
});

test('ipfs path validation rejects traversal and encoded separators', () => {
  for (const bad of ['/..', '/a/../b', '/%2e%2E/x', '/.', '/a%2Fb', '/a%5cb', '/a//b', 'noslash']) assert.equal(validIpfsPath(bad), false, bad);
  for (const good of ['', '/a.png', '/dir/a%20b.png']) assert.equal(validIpfsPath(good), true, good);
});

test('strict key check, referer and csv validation, unknown flag echo', async () => {
  const t = setup([asset]);
  try {
    const run1 = async (argv, env = {}) => { const stderr = sink(); const code = await run({ argv: [t.sample, t.csv, ...argv], env, transport: async () => { throw new Error('x'); }, stdout: sink(), stderr }); return { code, text: stderr.text }; };
    const bad = await run1([], { NFTCDN_KEY: 'AAAA', NFTCDN_SUBDOMAIN: 'aggro' });
    assert.equal(bad.code, 2);
    assert.doesNotMatch(bad.text, /AAAA/);
    assert.equal((await run1(['--baseline-only', '--referer', 'http://aggro.pro/'])).code, 2);
    assert.equal((await run1(['--baseline-only', '--concurrency', '65'])).code, 2);
    const flag = await run1(['--secret=hunter2']);
    assert.equal(flag.code, 2);
    assert.doesNotMatch(flag.text, /hunter2/);
    const nocsv = sink();
    assert.equal(await run({ argv: [t.sample, join(t.dir, 'missing', 'out.csv'), '--baseline-only'], env: {}, transport: async () => reply(200), stdout: sink(), stderr: nocsv }), 2);
    assert.match(nocsv.text, /ENOENT/);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('preflight 403 aborts with only the status', async () => {
  const t = setup([asset]);
  try {
    const stderr = sink();
    const code = await run({ argv: [t.sample, t.csv], env: { NFTCDN_KEY: PUBLIC_SAMPLE_KEY_B64, NFTCDN_SUBDOMAIN: 'preprod' }, transport: async () => reply(403, 0), stdout: sink(), stderr });
    assert.equal(code, 3);
    assert.match(stderr.text, /403/);
    assert.doesNotMatch(stderr.text, /tk=|nftcdn\.io|7FoxfBgV2k/);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('csv has connection and origin columns and a seed is reported', async () => {
  const t = setup([asset]);
  try {
    const stdout = sink();
    const code = await run({ argv: [t.sample, t.csv, '--seed', '7', '--concurrency', '2'], env: { NFTCDN_KEY: PUBLIC_SAMPLE_KEY_B64, NFTCDN_SUBDOMAIN: 'preprod' }, transport: async () => reply(200, 20), stdout, stderr: sink() });
    assert.equal(code, 0);
    const csv = readFileSync(t.csv, 'utf8').split('\n');
    assert.match(csv[0], /new_conn,connect_ms,origin_warm/);
    assert.match(stdout.text, /seed=7/);
    assert.ok(csv.slice(1).some((l) => l.includes(',true,5,true,')), 'some nftcdn request is origin_warm');
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

const HANDLE_POLICY = 'f0ff48bbb7bbe9d59a40f1ce90e9e9d0ff5002ec48f232b49ca0fb9a';
const HANDLE_UNITS = [
  [`${HANDLE_POLICY}000de14068616e7376616e6465727363686f74`, 'asset16zg5d0etf9lfpud6purv0r2mjqpyqn04a88vkt'],
  [`${HANDLE_POLICY}000de140636e66742e32303231`, 'asset1fmerqmwzg4see3drh95jkh24rly2u209rmtclk'],
  [`${HANDLE_POLICY}000de1406b6e65657061696e`, 'asset1xt0qpwn4zkexdas9kylx39sywgc0vln3yvspg7'],
];

test('CIP-14 matches Koios for three CIP-68 ADA Handle units', () => {
  for (const [unit, fp] of HANDLE_UNITS) assert.equal(cip14Fingerprint(unit.slice(0, 56), unit.slice(56)), fp);
});

test('sampler --unit adds not-in-catalogue CIP-68 entries with both fingerprints', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'nftcdn-sampler-'));
  const server = http.createServer((req, res) => {
    res.setHeader('content-type', 'application/json');
    res.end(req.url.startsWith('/collections') ? '[]' : JSON.stringify({ catalog: { collections: [], listings: [], offers: [], sales: [] } }));
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  try {
    const out = join(dir, 's.json');
    const summary = await runSampler([out, '--scan', '200', '--api', `http://127.0.0.1:${server.address().port}`, ...HANDLE_UNITS.flatMap(([u]) => ['--unit', u])], sink());
    assert.equal(summary.assets, 3);
    const data = JSON.parse(readFileSync(out, 'utf8'));
    for (const [i, a] of data.assets.entries()) {
      assert.equal(a.standard, 'cip-68');
      assert.equal(a.image, null);
      assert.equal(a.imageSkipReason, 'not-in-catalogue');
      assert.equal(a.fingerprint, HANDLE_UNITS[i][1]);
      assert.equal(a.refFingerprint, cip14Fingerprint(HANDLE_POLICY, `000643b0${a.assetNameHex.slice(8)}`));
      assert.equal(a.policyId, HANDLE_POLICY);
    }
  } finally { server.close(); rmSync(dir, { recursive: true, force: true }); }
});

test('benchmark gives not-in-catalogue assets nftcdn variants and the cip-68 probe but no variant a', async () => {
  const [unit, fp] = HANDLE_UNITS[0];
  const refFp = cip14Fingerprint(HANDLE_POLICY, `000643b0${unit.slice(64)}`);
  const entry = { id: 'a0001', policyId: HANDLE_POLICY, assetNameHex: unit.slice(56), unit, standard: 'cip-68', gif: false, image: null, imageSkipReason: 'not-in-catalogue', fingerprint: fp, refFingerprint: refFp };
  const t = setup([entry]);
  try {
    const urls = [];
    const meta = Buffer.from(JSON.stringify({ image: 'ipfs://QmUHdjHYQMVu33uHmsfYkeGnBJDPc8fQsaG6dRgZ6SY2Xr' }));
    const transport = async (url) => {
      urls.push(url);
      if (url.includes('/metadata?')) return { ...reply(200, 0), body: (async function* () { yield meta; })() };
      return reply(url.includes(refFp) ? 404 : 200, 0);
    };
    const stdout = sink();
    const code = await run({ argv: [t.sample, t.csv, '--concurrency', '2'], env: { NFTCDN_KEY: PUBLIC_SAMPLE_KEY_B64, NFTCDN_SUBDOMAIN: 'preprod' }, transport, stdout, stderr: sink() });
    assert.equal(code, 0);
    assert.ok(urls.length > 0 && urls.every((u) => u.includes('nftcdn.io')));
    assert.ok(urls.some((u) => u.includes(refFp)), 'reference fingerprint probed');
    assert.match(stdout.text, /cip-68 probe[^\n]*\n1 0 0 0/);
    assert.match(stdout.text, /missing-ours by skip reason: \{"not-in-catalogue":1\}/);
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('an existing csv is never overwritten', async () => {
  const t = setup([asset]);
  try {
    writeFileSync(t.csv, 'keep me');
    const stderr = sink();
    const code = await run({ argv: [t.sample, t.csv, '--baseline-only'], env: {}, transport: async () => reply(200), stdout: sink(), stderr });
    assert.equal(code, 2);
    assert.match(stderr.text, /EEXIST/);
    assert.equal(readFileSync(t.csv, 'utf8'), 'keep me');
  } finally { rmSync(t.dir, { recursive: true, force: true }); }
});

test('--api accepts localhost http through the real transport; other http is refused', async () => {
  const server = http.createServer((req, res) => { res.setHeader('content-type', 'image/png'); res.end(Buffer.alloc(7)); });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const t = setup([asset]);
  try {
    const stdout = sink();
    const code = await run({ argv: [t.sample, t.csv, '--baseline-only', '--api', `http://127.0.0.1:${server.address().port}`], env: {}, stdout, stderr: sink() });
    assert.equal(code, 0);
    const rows = readFileSync(t.csv, 'utf8').trim().split('\n').slice(1);
    assert.equal(rows.length, 4);
    assert.ok(rows.every((l) => l.split(',')[5] === '200'));
    const refused = await measure(createTransport(), 'http://example.invalid/x', { timeout: 1000 });
    assert.equal(refused.error, 'network');
  } finally { server.close(); rmSync(t.dir, { recursive: true, force: true }); }
});

test('httpsTransport against a local TLS server', async (ctx) => {
  const dir = mkdtempSync(join(tmpdir(), 'nftcdn-tls-'));
  try {
    try {
      execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', join(dir, 'k.pem'), '-out', join(dir, 'c.pem'), '-days', '1', '-subj', '/CN=localhost', '-addext', 'subjectAltName=IP:127.0.0.1,DNS:localhost'], { stdio: 'ignore' });
    } catch { ctx.skip('openssl unavailable'); return; }
    const key = readFileSync(join(dir, 'k.pem')), cert = readFileSync(join(dir, 'c.pem'));
    const hits = { loop: 0 };
    const server = https.createServer({ key, cert }, (req, res) => {
      const u = req.url;
      if (u === '/ok') { res.setHeader('content-type', 'image/webp'); res.end(Buffer.alloc(10)); }
      else if (u.startsWith('/redir/')) {
        const n = Number(u.slice(7));
        if (n === 0) res.end('done');
        else { res.statusCode = 302; res.setHeader('location', `/redir/${n - 1}`); res.end('moved'); }
      } else if (u === '/loop') { hits.loop++; res.statusCode = 302; res.setHeader('location', '/loop'); res.end(); }
      else if (u === '/to-http') { res.statusCode = 302; res.setHeader('location', 'http://127.0.0.1:1/x'); res.end(); }
      else if (u === '/big') { res.write(Buffer.alloc(1024 * 1024)); const iv = setInterval(() => { if (!res.write(Buffer.alloc(1024 * 1024))) return; }, 1); res.on('close', () => clearInterval(iv)); }
      else if (u === '/slow') { /* never answers */ }
      else { res.statusCode = 404; res.end(); }
    });
    await new Promise((r) => server.listen(0, '127.0.0.1', r));
    const base = `https://127.0.0.1:${server.address().port}`;
    const transport = createTransport({ ca: cert });
    try {
      const first = await measure(transport, `${base}/ok`, { timeout: 5000 });
      assert.equal(first.status, 200);
      assert.equal(first.newConn, true);
      const second = await measure(transport, `${base}/ok`, { timeout: 5000 });
      assert.equal(second.newConn, false, 'keep-alive socket is reused');
      assert.equal(second.connectMs, 0);

      const redirected = await measure(transport, `${base}/redir/2`, { timeout: 5000 });
      assert.equal(redirected.status, 200);
      assert.equal(redirected.newConn, false, 'drained redirect bodies keep the socket pooled');

      const plain = await measure(transport, `${base}/to-http`, { timeout: 5000 });
      assert.equal(plain.status, 302);
      assert.equal(plain.error, 'status');

      const noFollow = await measure(transport, `${base}/redir/2`, { timeout: 5000, followRedirects: false });
      assert.equal(noFollow.status, 302);

      const loop = await measure(transport, `${base}/loop`, { timeout: 5000 });
      assert.equal(loop.status, 302);
      assert.equal(hits.loop, 4, 'initial request plus three followed hops');

      const big = await measure(transport, `${base}/big`, { timeout: 10000 });
      assert.equal(big.error, 'size-limit');

      const slow = await measure(transport, `${base}/slow`, { timeout: 200 });
      assert.equal(slow.error, 'timeout');
    } finally { transport.destroy?.(); server.closeAllConnections?.(); server.close(); }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});
