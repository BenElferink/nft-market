import { discoverHolderHints, readAppNetwork } from "@aggro/tx";
import { publicAPI } from "./public-api";

/** Public configuration selects candidates; only the server establishes eligibility. */
export async function discoverConfiguredHolderHints(getUtxos: () => Promise<string[] | null | undefined>, signal?: AbortSignal) {
  const network = readAppNetwork();
  const config = await publicAPI.publicConfig({ signal, deadlineMs: 10_000, cache: "no-store" });
  if (signal?.aborted) throw new DOMException("Holder verification cancelled.", "AbortError");
  const benefits = config.benefits;
  if (config.network !== network || benefits?.network !== network || !benefits.version) throw new Error("Holder configuration is unavailable for this network. Retry or continue without the holder benefit.");
  const categories = benefits.categories;
  if (!Array.isArray(categories) || categories.length > 2 || categories.some(category => !/^[a-f0-9]{56}$/.test(category.policyId)) || new Set(categories.map(category => category.policyId)).size !== categories.length) throw new Error("Holder configuration exceeds safe category limits.");
  if (!categories.length) return [];
  // CIP-30 pagination is optional and has no capability advertisement. A single
  // bounded request avoids treating unsupported pagination as a complete scan.
  const outputs = await getUtxos();
  if (signal?.aborted) throw new DOMException("Holder verification cancelled.", "AbortError");
  if (outputs === null) return [];
  if (!outputs) throw new Error("The wallet did not return its holdings. Retry or continue without the holder benefit.");
  return discoverHolderHints(outputs, categories.map(category => category.policyId));
}
