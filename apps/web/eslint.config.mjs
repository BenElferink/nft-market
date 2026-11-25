import { defineConfig, globalIgnores } from "eslint/config";
import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";

// Page content scrolls with the page (docs/storefront-design.md, "Window feeds"): lists use
// components/window-feed.tsx, and a box with its own scrollbar is only allowed in a drawer or a popup.
const SCROLL_CLASS = "/(^|[\\s:])overflow-(y-)?(auto|scroll)($|[\\s])/";
const NO_SCROLL_BOX = "Page content must not own a scroll box: use components/window-feed.tsx for lists. Only drawers and popups may scroll inside (see docs/storefront-design.md).";

const eslintConfig = defineConfig([
  ...nextVitals,
  ...nextTs,
  {
    files: ["src/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-imports": ["error", {
        paths: [{ name: "@tanstack/react-virtual", importNames: ["useVirtualizer"], message: "useVirtualizer needs a scroll element of its own. Page lists use useWindowVirtualizer through components/window-feed.tsx." }],
        patterns: [{ group: ["**/virtual-grid", "**/use-infinite-results", "**/use-cursor-results"], message: "Those nested-scroller components are retired. Use components/window-feed.tsx with lib/use-feed-pages.ts." }],
      }],
      "no-restricted-syntax": ["error",
        { selector: `JSXAttribute[name.name='className'] Literal[value=${SCROLL_CLASS}]`, message: NO_SCROLL_BOX },
        { selector: `JSXAttribute[name.name='className'] TemplateElement[value.raw=${SCROLL_CLASS}]`, message: NO_SCROLL_BOX },
        { selector: "JSXAttribute[name.name='style'] Property[key.name='overflowY']", message: NO_SCROLL_BOX },
      ],
    },
  },
  {
    // The places a scroll box is allowed: drawer bodies and their activity list, and the search popup.
    // The operator console's code blocks scroll within a panel, not a page list.
    files: ["src/components/drawer.tsx", "src/components/activity-feed.tsx", "src/components/global-search.tsx", "src/components/registry-operator.tsx"],
    rules: { "no-restricted-syntax": "off" },
  },
  {
    files: ["src/components/activity-feed.tsx"],
    rules: { "no-restricted-imports": "off" },
  },
  // Override default ignores of eslint-config-next.
  globalIgnores([
    // Default ignores of eslint-config-next:
    ".next/**",
    "out/**",
    "build/**",
    "next-env.d.ts",
  ]),
]);

export default eslintConfig;
