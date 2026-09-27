import path from "node:path";

const webRoot = path.resolve("apps/web");

function quote(value) {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

/** Staged storefront files. ESLint warnings fail, matching `pnpm lint`. */
export default {
  "apps/web/**/*.{js,jsx,mjs,cjs,ts,tsx}": (files) => {
    const args = files.map((file) => quote(path.relative(webRoot, path.resolve(file)))).join(" ");
    return `pnpm --filter web exec eslint --max-warnings=0 --no-warn-ignored ${args}`;
  },
};
