# Repository guidance

Use [development guidance](docs/development.md) for architecture boundaries,
verification commands and quality standards. The [README](README.md) maps the
workspace and links the current technical references.

- Inspect the working tree and affected producers, consumers and tests before
  editing. Preserve unrelated changes and keep the implementation focused on
  the requested outcome.
- Verify behavior across affected entry points and states. Run the relevant
  checks, review the final combined diff for bugs and security implications,
  and report checks that failed, skipped or could not run.
- Update technical documentation when behavior, configuration or supported
  workflows change. Keep architecture, APIs, contracts and operator runbooks
  in this repository; keep plans, progress, audit evidence and handoffs in
  Linear's **Aggro (NFT Market)** team. Verify the team mapping before writes,
  preserve assignees and reuse existing issues and focused projects. Use the
  [project directory](https://linear.app/yulegent/document/aggro-project-directory-and-organization-record-5530c931d106)
  to locate them. [Mainnet Launch Readiness](https://linear.app/yulegent/project/mainnet-launch-readiness-923ba0f26fcb)
  owns cross-feature release acceptance and operator activation.
- Keep wallet signing, on-chain actions, destructive operations, publication,
  merging and production deployment within the explicitly authorized scope.
  Never expose keys or credentials, bypass safeguards or use real funds for QA.
- Preserve the [market activation boundary](docs/market-activation.md): source,
  local tests, merges and release installation do not establish deployment,
  settlement or live readiness. Activation is a separate approved operator action.
- Finish with the requested outcome, checks actually run and any remaining
  blocker. Distinguish implementation, testing, deployment and deployment
  verification whenever those stages apply.
