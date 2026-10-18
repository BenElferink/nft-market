/** Deterministic QA-only artwork. Run identically for baseline/final lab samples.
 * Never writes production public assets, downloads art, or represents real NFTs.
 */
import { basename, resolve } from "node:path";
import { access, writeFile } from "node:fs/promises";
const root = resolve(process.argv[2] ?? "");
if (!basename(root).startsWith("aggro-storefront-qa-") && basename(root) !== "aggro-market-reference-baseline") throw Error("Pass the printed disposable QA snapshot directory.");
const output = resolve(root, "apps/web/public/art");
await access(output);
for (const [kind, width, height] of [["banner", 1600, 1100], ["logo", 400, 400], ["token", 1000, 1000]]) {
  const shapes = Array.from({ length: 24 }, (_, index) => {
    const x = (index * 173 + 80) % width, y = (index * 127 + 70) % height;
    const size = 34 + (index * 31) % 130;
    return `<rect x="${x}" y="${y}" width="${size}" height="${size}" rx="${size / 3}" fill="${["#a58aff", "#f4ad68", "#e7c7ff", "#ffd2b3"][index % 4]}" opacity="${0.1 + (index % 5) * 0.06}" transform="rotate(${index * 17} ${x} ${y})"/>`;
  }).join("");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}"><defs><linearGradient id="bg" x2="1" y2="1"><stop stop-color="#21123b"/><stop offset=".55" stop-color="#7843a2"/><stop offset="1" stop-color="#d88c69"/></linearGradient><radialGradient id="orb"><stop stop-color="#ffe5c7"/><stop offset=".45" stop-color="#bb93ff"/><stop offset="1" stop-color="#583483"/></radialGradient><filter id="grain"><feTurbulence type="fractalNoise" baseFrequency=".55" numOctaves="3" seed="17"/><feColorMatrix type="saturate" values="0"/><feComponentTransfer><feFuncA type="linear" slope=".11"/></feComponentTransfer><feBlend in="SourceGraphic" mode="soft-light"/></filter></defs><rect width="100%" height="100%" fill="url(#bg)"/><g filter="url(#grain)">${shapes}<circle cx="${width * .53}" cy="${height * .39}" r="${height * .29}" fill="url(#orb)"/><path d="M ${width * .23} ${height * .8} Q ${width * .48} ${height * .24} ${width * .78} ${height * .84} Z" fill="#201039" opacity=".65"/><ellipse cx="${width * .53}" cy="${height * .42}" rx="${width * .32}" ry="${height * .08}" fill="none" stroke="#ffe6ce" stroke-width="${width * .018}" transform="rotate(-28 ${width * .53} ${height * .42})"/></g><text x="${width * .05}" y="${height * .08}" font-family="sans-serif" font-size="${width * .018}" letter-spacing="3" fill="#fff0dd" opacity=".8">QA / MOCK COLLECTION ART</text></svg>`;
  await writeFile(resolve(output, `${kind}.svg`), svg);
}
console.log(`Mock reference artwork written only in ${output}`);
