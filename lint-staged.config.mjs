import path from "node:path";

const webRoot = path.resolve("apps/web");

function quote(value) {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

/** Staged storefront files. ESLint warnings fail, matching `bun run lint`. */
export default {
  "apps/web/**/*.{js,jsx,mjs,cjs,ts,tsx}": (files) => {
    const args = files.map((file) => quote(path.relative(webRoot, path.resolve(file)))).join(" ");
    return `bun run --cwd apps/web eslint --max-warnings=0 --no-warn-ignored ${args}`;
  },
};
