<!-- BEGIN:nextjs-agent-rules -->

# This is NOT the Next.js you know

This version has breaking changes — APIs, conventions, and file structure may all differ from your training data. Read the relevant guide in `node_modules/next/dist/docs/` (resolved from this file's directory; in monorepos the `next` package may not be visible from the repo root) before writing any code. Heed deprecation notices.

This block is written and re-added by `next dev` — verify at `node_modules/next/dist/server/lib/generate-agent-files.js`. Removing it from a diff only re-creates the uncommitted change; committing it with your work keeps the tree clean.

<!-- END:nextjs-agent-rules -->

# Aggro web application rules

Read the repository-root [`AGENTS.md`](../../AGENTS.md) for the completion,
testing, documentation, bug-hunt, and security standards. These web-specific
rules add coverage for the storefront and do not replace the repository rules.

## Trace the complete web flow

- For a user-facing change, trace the route/page through its data source,
  server and client components, shared primitives, state transitions, and
  action/API boundary. Search all consumers of changed props, selectors, CSS
  classes, and test IDs before changing a shared contract.
- Check all affected storefront contexts: home, collection, asset, wallet,
  search, header, and dialogs where relevant. Include carousel/list modes,
  filters, chain/theme/wallet states, and loading/empty/error states that use
  the changed component.
- Keep responsive sizing, content overflow, keyboard interaction, focus
  visibility, and accessible names in the acceptance criteria for UI work.
  Verify the rendered page at narrow, medium, and wide layouts when the change
  can alter layout.

## Web verification

- Use the component or route tests closest to the behavior, then run the web
  lint and TypeScript checks for the affected package. Add integration or
  browser coverage when a component test cannot verify routing, responsive
  behavior, browser layout, or the full user action.
- Inspect browser console/runtime errors and the final diff for visual work
  when the local app can be run. For wallet, purchase, offer, or other
  transaction changes, test eligibility and rejection paths as well as the
  successful path; never use real funds or production actions for QA.
- Update web-facing help, labels, comments, and docs when the behavior or
  interaction changes. Do not leave obsolete copy or selectors behind.
