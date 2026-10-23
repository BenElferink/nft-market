import { Time } from "@evolution-sdk/evolution";
import { evolutionChain } from "./evolution.ts";
import type { FeeQuote } from "./fees.ts";
import type { NetworkId } from "./network.ts";

type QuoteExpiry = Pick<FeeQuote, "network" | "expiresAt" | "expiresAtSlot">;

/** The private quote's wall clock and provider-tip slot bound are independent.
 * Use the earliest deadline; protocol planners may further shorten it. */
export function transactionValidityDeadline(now: bigint, quote?: QuoteExpiry, network?: NetworkId): bigint {
  let deadline = now + 300_000n;
  if (!quote) return deadline;
  if (quote.network !== "mainnet" && quote.network !== "preprod" && quote.network !== "preview" || network !== undefined && quote.network !== network) throw new Error("Fee quote network differs from this transaction.");
  const wallExpiry = Date.parse(quote.expiresAt);
  if (!Number.isSafeInteger(wallExpiry) || typeof quote.expiresAtSlot !== "string" || !/^[1-9][0-9]{0,19}$/.test(quote.expiresAtSlot) || BigInt(quote.expiresAtSlot) > 0xffffffffffffffffn) throw new Error("Invalid fee quote expiry.");
  const slotExpiry = Time.slotToUnixTime(BigInt(quote.expiresAtSlot), evolutionChain(quote.network).slotConfig);
  for (const expiry of [BigInt(wallExpiry), slotExpiry]) if (expiry < deadline) deadline = expiry;
  if (deadline <= now) throw new Error("Fee quote has expired; refresh before signing.");
  return deadline;
}
