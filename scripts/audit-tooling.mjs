import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const advisoryId = 'GHSA-vfj7-8cjw-p6xm';
const cve = 'CVE-2026-93687';
const lintPath = 'apps__web>eslint-config-next>@next/eslint-plugin-next>fast-glob>micromatch>braces';

// pnpm 10 --ignore writes a global package.json exception. Evaluate the full
// unmodified report instead, with an exact advisory/version/tooling path gate.
export function checkToolingAudit(report, status) {
  if (![0, 1].includes(status) || !report || typeof report.advisories !== 'object' || report.advisories === null || Array.isArray(report.advisories) || !Array.isArray(report.muted) || report.muted.length || !report.metadata?.vulnerabilities) {
    throw new Error('Dependency audit failed or returned an unsupported report.');
  }
  const advisories = Object.values(report.advisories);
  const counts = Object.values(report.metadata.vulnerabilities);
  if (!counts.every(n => Number.isSafeInteger(n) && n >= 0) || counts.reduce((sum, n) => sum + n, 0) !== advisories.length || (advisories.length > 0) !== (status === 1)) {
    throw new Error('Dependency audit counts or exit status do not match its report.');
  }
  for (const advisory of advisories) {
    if (advisory.module_name !== 'braces' || advisory.github_advisory_id !== advisoryId || advisory.cves?.length !== 1 || advisory.cves[0] !== cve || advisory.patched_versions !== '<0.0.0' || !Array.isArray(advisory.findings) || !advisory.findings.length || !advisory.findings.every(f => f.version === '3.0.3' && Array.isArray(f.paths) && f.paths.length > 0 && f.paths.every(p => p === lintPath))) {
      throw new Error(`Unexcepted dependency advisory: ${advisory.github_advisory_id ?? 'unknown'}`);
    }
  }
  return advisories.length;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    const manifest = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
    if (manifest.pnpm?.auditConfig?.ignoreCves?.length || manifest.pnpm?.auditConfig?.ignoreGhsas?.length) {
      throw new Error('Remove global advisory exceptions before running the tooling audit.');
    }
    const result = spawnSync('pnpm', ['audit', '--json'], { encoding: 'utf8', timeout: 120_000, maxBuffer: 8_000_000 });
    if (result.error) throw result.error;
    const count = checkToolingAudit(JSON.parse(result.stdout), result.status);
    console.log(`Tooling audit passed; ${count} exact lint-only advisory exception(s).`);
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
