# Dependency advisory policy

The workspace checks production dependencies and development tools without
advisory exceptions. CI first runs `bun audit --prod`, then tests and runs
`node scripts/audit-tooling.mjs` against the unmodified full audit JSON. Every
reported advisory fails, regardless of severity, dependency path, or whether a
patched version exists. Registry errors, unsupported reports, and an exit status
that does not match the report also fail.

Do not use `bun audit --ignore`: it hides the advisory from the
gate. New findings must remain visible
until remediation is verified; this policy does not imply a clean current audit.

The former lint-only exception for `braces@3.0.3`, CVE-2026-93687 /
GHSA-vfj7-8cjw-p6xm, was removed after GitHub
[withdrew the advisory on October 23, 2026](https://github.com/advisories/GHSA-vfj7-8cjw-p6xm)
because it was not practically exploitable. No dependency upgrade or glob API
substitution is required for that withdrawal. If the advisory is reported again,
the tooling gate fails rather than restoring the exception.

The scoped `@typescript-eslint/typescript-estree>minimatch` override selects
`11.0.10` for [GHSA-g3hv-75wg-m249](https://github.com/isaacs/minimatch/security/advisories/GHSA-g3hv-75wg-m249).
The parser's upstream range still selects affected 10.x versions. Its consumer
uses `minimatch(filePath, pattern, { dot: true })` for default-project admission;
keep matching and typed-parser admission/rejection checks when updating this
boundary. Other minimatch consumers retain their own compatible major versions.
Remove this override once the parser directly requires a patched release.

The December 2026 overrides pin patched transitive releases without changing
direct dependencies: `ws` 7.5.14 and 8.23.1 (GHSA-37g9-w4hg-h9qr, under
`@ada-anvil/weld`'s Solana client), `@effect/platform` 0.97.1
(GHSA-chp3-j5qr-2vfr, under Evolution), `cross-spawn` 7.1.1
(GHSA-w3gc-668g-rf8f), `semver` 6.3.2 and 7.8.6 (GHSA-rfgr-cjwv-66j6),
`minimatch` 11.0.10 for every 11.x consumer, and `terser` 5.51.4 (development
tooling). Remove each once its parent requires a patched release.

`jsdom` 31 (unit tests only) replaces 26 because its `parse5` 8.1.1 carries the fix
for GHSA-wp8c-jm64-5g84.
