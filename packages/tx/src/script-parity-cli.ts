import { compileRelease } from "./release-cli.ts";
import fixtures from "../test-fixtures/releases.json";

// Explicit private fixture: no public environment seed or production release.
const expected = fixtures.preview;
const actual = compileRelease("preview", expected.seed, expected.id);
if (JSON.stringify(actual) !== JSON.stringify(expected)) {
  for (const name of ["ask", "bid", "registry"] as const) {
    if (actual.scripts[name].cbor !== expected.scripts[name].cbor || actual.scripts[name].hash !== expected.scripts[name].hash || actual.scripts[name].address !== expected.scripts[name].address) throw new Error(`${name} release differs from independently applied Aiken fixture`);
  }
}
console.info("[contracts:parity] Aiken-applied release bytes, hashes and addresses match browser fixtures.");
