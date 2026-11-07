# Dependency advisory policy

The workspace checks production dependencies and development tools without
advisory exceptions. CI first runs `pnpm audit --prod`, then tests and runs
`node scripts/audit-tooling.mjs` against the unmodified full audit JSON. Every
reported advisory fails, regardless of severity, dependency path, or whether a
patched version exists. Registry errors, unsupported or muted reports, and
inconsistent counts or exit status also fail.

The tooling gate rejects workspace-wide `auditConfig.ignoreCves` and
`auditConfig.ignoreGhsas` entries. Do not use `pnpm audit --ignore`: pnpm 10 writes
that exception into the workspace manifest. New findings must remain visible
until remediation is verified; this policy does not imply a clean current audit.

The former lint-only exception for `braces@3.0.3`, CVE-2026-93687 /
GHSA-vfj7-8cjw-p6xm, was removed after GitHub
[withdrew the advisory on October 23, 2026](https://github.com/advisories/GHSA-vfj7-8cjw-p6xm)
because it was not practically exploitable. No dependency upgrade or glob API
substitution is required for that withdrawal. If the advisory is reported again,
the tooling gate fails rather than restoring the exception.

The scoped `@typescript-eslint/typescript-estree>minimatch` override selects
`11.0.1` for [GHSA-g3hv-75wg-m249](https://github.com/isaacs/minimatch/security/advisories/GHSA-g3hv-75wg-m249).
The parser's upstream range still selects affected 10.x versions. Its consumer
uses `minimatch(filePath, pattern, { dot: true })` for default-project admission;
keep matching and typed-parser admission/rejection checks when updating this
boundary. Other minimatch consumers retain their own compatible major versions.
Remove this override once the parser directly requires a patched release.
