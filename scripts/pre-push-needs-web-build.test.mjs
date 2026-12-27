import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { needsWebBuild, touchesWebInputs } from './pre-push-needs-web-build.mjs';

const script = join(dirname(fileURLToPath(import.meta.url)), 'pre-push-needs-web-build.mjs');
const ZERO = '0'.repeat(40);
const dir = mkdtempSync(join(tmpdir(), 'prepush-'));
const git = (...a) => execFileSync('git', a, { cwd: dir, encoding: 'utf8' }).trim();
const commit = (file, msg) => {
  mkdirSync(dirname(join(dir, file)), { recursive: true });
  writeFileSync(join(dir, file), msg + Math.random());
  git('add', '-A');
  git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', msg);
  return git('rev-parse', 'HEAD');
};
git('init', '-q', '-b', 'main');
const root = commit('README.md', 'root');
git('update-ref', 'refs/remotes/origin/main', root);
const line = (local, remote) => `refs/heads/x ${local} refs/heads/x ${remote}\n`;

test.after(() => rmSync(dir, { recursive: true, force: true }));

test('backend-only push skips the build', () => {
  const sha = commit('backend/internal/a.go', 'be');
  assert.equal(needsWebBuild(line(sha, root), { cwd: dir }), false);
  assert.equal(spawnSync('node', [script], { cwd: dir, input: line(sha, root) }).status, 1);
});

test('push touching apps/web builds', () => {
  const sha = commit('apps/web/src/page.tsx', 'web');
  assert.equal(needsWebBuild(line(sha, root), { cwd: dir }), true);
  assert.equal(spawnSync('node', [script], { cwd: dir, input: line(sha, root) }).status, 0);
});

test('shared inputs build', () => {
  for (const f of ['packages/types/a.ts', 'bun.lock', 'package.json', 'bunfig.toml', 'tsconfig.base.json', 'patches/x.patch']) {
    assert.equal(touchesWebInputs([f]), true, f);
  }
  for (const f of ['backend/go.mod', 'docs/a.md', 'scripts/a.mjs', 'deploy/x.yml', '.husky/pre-push']) {
    assert.equal(touchesWebInputs([f]), false, f);
  }
});

test('new branch compares against merge-base with origin/main', () => {
  git('checkout', '-q', '-b', 'feat', root);
  const sha = commit('backend/b.go', 'be2');
  assert.equal(needsWebBuild(line(sha, ZERO), { cwd: dir }), false);
  const sha2 = commit('packages/api/a.ts', 'pk');
  assert.equal(needsWebBuild(line(sha2, ZERO), { cwd: dir }), true);
});

test('unknown range, missing origin/main, deleted ref and malformed input build', () => {
  const sha = git('rev-parse', 'HEAD');
  assert.equal(needsWebBuild(line(sha, 'f'.repeat(40)), { cwd: dir }), true);
  assert.equal(needsWebBuild(line(sha, ZERO), { cwd: dir, mainRef: 'origin/missing' }), true);
  assert.equal(needsWebBuild(line(ZERO, sha), { cwd: dir }), true);
  assert.equal(needsWebBuild('garbage\n', { cwd: dir }), true);
});

test('any web-touching ref among several builds; no refs skips', () => {
  const be = git('rev-parse', 'feat~1');
  assert.equal(needsWebBuild(line(be, root) + line(git('rev-parse', 'HEAD'), root), { cwd: dir }), true);
  assert.equal(needsWebBuild('', { cwd: dir }), false);
});

// End to end: the real hook, run the way husky 9 runs it (`sh -e`), with a stub bun.
const hookSrc = join(dirname(script), '..', '.husky', 'pre-push');
const runHook = (stdin, helperSource) => {
  const work = mkdtempSync(join(tmpdir(), 'prepush-hook-'));
  mkdirSync(join(work, 'bin'));
  mkdirSync(join(work, 'scripts'));
  mkdirSync(join(work, '.husky'));
  writeFileSync(join(work, 'bin', 'bun'), '#!/bin/sh\necho "$@" >> "$BUN_LOG"\n', { mode: 0o755 });
  copyFileSync(hookSrc, join(work, '.husky', 'pre-push'));
  if (helperSource) writeFileSync(join(work, 'scripts', 'pre-push-needs-web-build.mjs'), helperSource);
  else copyFileSync(script, join(work, 'scripts', 'pre-push-needs-web-build.mjs'));
  const log = join(work, 'bun.log');
  writeFileSync(log, '');
  const r = spawnSync('sh', ['-e', '.husky/pre-push'], {
    cwd: work,
    input: stdin,
    encoding: 'utf8',
    env: { ...process.env, PATH: `${join(work, 'bin')}:${process.env.PATH}`, BUN_LOG: log, GIT_DIR: join(dir, '.git') },
  });
  const calls = readFileSync(log, 'utf8').split('\n').filter(Boolean);
  rmSync(work, { recursive: true, force: true });
  return { status: r.status, calls, out: r.stdout + r.stderr };
};

test('hook as husky runs it: backend-only push lints, skips build, exits 0', () => {
  const sha = commit('backend/c.go', 'be3');
  const r = runHook(line(sha, git('rev-parse', `${sha}~1`)));
  assert.equal(r.status, 0, r.out);
  assert.deepEqual(r.calls, ['run lint']);
});

test('hook as husky runs it: apps/web push lints and builds', () => {
  const sha = commit('apps/web/src/b.tsx', 'web2');
  const r = runHook(line(sha, git('rev-parse', `${sha}~1`)));
  assert.equal(r.status, 0, r.out);
  assert.deepEqual(r.calls, ['run lint', 'run --cwd apps/web build']);
});

test('hook as husky runs it: garbage stdin and a crashing helper build', () => {
  assert.deepEqual(runHook('garbage\n').calls, ['run lint', 'run --cwd apps/web build']);
  const r = runHook(line(git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD~1')), 'process.exit(2);\n');
  assert.equal(r.status, 0, r.out);
  assert.deepEqual(r.calls, ['run lint', 'run --cwd apps/web build']);
});
