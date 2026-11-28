---
name: storefront-ui
description: Use for any change to apps/web UI (components, pages, globals.css, buttons, drawers, menus, cards, search, header). Enforces the storefront's shared primitives and consistency rules and the pre-REVIEW checklist.
---

# Storefront UI changes

Read the "Consistency rules" section of `docs/storefront-design.md` first; it is the source of truth. In short:

- Use shared primitives only: `ui/button.tsx` (`Button` default/`small`, `IconButton`, `IconLink`, card `btn-card` / `btn-card-icon`), `nav-link.tsx` rows (`NavLink`, `NavDrawerLink`, `NavDrawerExternalLink`), `glass-*` surfaces, `Badge`. No one-off padding, height or colour classes on interactive elements; add the missing variant to the primitive.
- A new element in a group matches its siblings: same component, list, gap, height, alignment, icon treatment. A row group either has icons on every row (shared `icon` slot) or on none; never drop an icon to make a row fit; give the row one. Never add a separate container with its own spacing for one more item.
- Reuse the shared glass recipe; do not invent a new fill or blur. Move the element out of a backdrop-filter ancestor if the blur is not visible.
- Reserve the height of anything that appears after first paint.

- Never remove or hide an existing feature or control unless Ben asked for exactly that. List any removal under Risks in the PR, quoting his request.

## Before REVIEW

1. Open the element next to its siblings in a real browser (desktop 1280 and phone 390, light and dark) and compare height, padding, left edge, font and gap by eye and by `getBoundingClientRect`.
2. Search for the classes you used on interactive elements; if they differ from a sibling's, use the primitive instead.
3. Add or update a test that fails when siblings stop sharing the same component classes (see `site-header.test.tsx`).
4. Proof: before and after screenshots in context, at both widths and both themes.
5. Lint, types, the tests you touched; one `next build` only when the change reaches build-time code.
