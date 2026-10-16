import { holderWalletFields } from "./holder-benefits";
import { publicAPI } from "./public-api";
import { readAppNetwork } from "@aggro/tx";
import type { WalletSession } from "@/components/wallet-session";

// Identity proofs are deliberately held only in memory and never persisted.
const sessions = new Map<string, { token: string; expires: number }>();
export function loyaltyKey(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  return JSON.stringify([readAppNetwork(), session.networkId, session.address, session.stakeAddress]);
}
export function loyaltyWallet(session: Pick<WalletSession, "address" | "addresses" | "stakeAddress" | "networkId">) {
  if (!session.address) throw new Error("Connect your Cardano wallet.");
  return { changeAddress: session.address, addresses: session.addresses, stakeAddress: session.stakeAddress, ...holderWalletFields(session) };
}
export function loyaltyToken(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  const stored = sessions.get(loyaltyKey(session));
  if (!stored) return undefined;
  if (stored.expires <= Date.now()) { throw new Error("Your fee identity proof expired. Verify your wallet again before requesting a fee."); }
  return stored.token;
}
export async function verifyLoyalty(session: WalletSession, isCurrent: () => boolean = () => true, signal?: AbortSignal) {
  if (!session.signLoyaltyData || !session.canSignData) throw new Error("This wallet does not support identity proofs. You can trade at base fees.");
  const key = loyaltyKey(session);
  const challenge = await publicAPI.loyaltyChallenge({ ...(signal ? { signal } : {}), body: { wallet: loyaltyWallet(session) } });
  if (!isCurrent()) throw new Error("The wallet changed. Verify the current wallet again.");
  const signed = await session.signLoyaltyData(challenge.address, challenge.message, key);
  const proof = await publicAPI.loyaltyVerify({ ...(signal ? { signal } : {}), body: { challengeId: challenge.challengeId, ...signed } });
  if (!isCurrent()) throw new Error("The wallet changed. Verify the current wallet again.");
  sessions.set(key, { token: proof.sessionToken, expires: Date.parse(proof.expiresAt) });
}
/** Explicit user choice: discard only this browser session's proof, never earned history. */
export function forgetLoyaltyProof(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  sessions.delete(loyaltyKey(session));
}
