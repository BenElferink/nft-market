import assert from 'node:assert/strict';
import test from 'node:test';
import { checkToolingAudit } from './audit-tooling.mjs';

const advisory = {
  module_name: 'braces', github_advisory_id: 'GHSA-vfj7-8cjw-p6xm',
  cves: ['CVE-2026-93687'], patched_versions: '<0.0.0',
  findings: [{ version: '3.0.3', paths: ['apps__web>eslint-config-next>@next/eslint-plugin-next>fast-glob>micromatch>braces'] }],
};
function report(rows) { return { advisories: Object.fromEntries(rows.map((a, i) => [i, a])), muted: [], metadata: { vulnerabilities: { high: rows.length } } }; }
test('a clean audit passes', () => {
  assert.equal(checkToolingAudit(report([]), 0), 0);
});
test('the former exact lint-only exception is rejected', () => {
  assert.throws(() => checkToolingAudit(report([advisory]), 1), /Dependency advisories reported: GHSA-vfj7-8cjw-p6xm/);
});
test('all advisories fail regardless of path, version, fix or severity', () => {
  for (const row of [
    { ...advisory, findings: [{ version: '3.0.3', paths: ['apps__web>runtime>braces'] }] },
    { ...advisory, github_advisory_id: 'GHSA-new' },
    { ...advisory, patched_versions: '>=3.0.4' },
    { ...advisory, cves: [...advisory.cves, 'CVE-new'] },
    { ...advisory, findings: [{ version: '3.0.4', paths: ['another>tool>braces'] }] },
  ]) assert.throws(() => checkToolingAudit(report([row]), 1));
  assert.throws(() => checkToolingAudit(report([advisory, { ...advisory, module_name: 'runtime' }]), 1));
  assert.throws(() => checkToolingAudit({ ...report([advisory]), metadata: { vulnerabilities: { low: 1 } } }, 1));
});
test('registry errors, ignored reports and inconsistent counts fail', () => {
  assert.throws(() => checkToolingAudit({ error: 'registry unavailable' }, 1));
  assert.throws(() => checkToolingAudit(report([]), 2));
  assert.throws(() => checkToolingAudit({ ...report([]), muted: ['hidden'] }, 0));
  assert.throws(() => checkToolingAudit({ ...report([]), metadata: { vulnerabilities: { high: 1 } } }, 0));
  assert.throws(() => checkToolingAudit(report([advisory]), 0));
  assert.throws(() => checkToolingAudit(report([]), 1));
  assert.throws(() => checkToolingAudit({ ...report([]), metadata: { vulnerabilities: { high: -1 } } }, 0));
  assert.throws(() => checkToolingAudit({ ...report([]), advisories: [] }, 0));
});
