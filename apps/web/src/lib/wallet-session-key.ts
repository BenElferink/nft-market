import type { WalletSession } from "@/components/wallet-session";

const tokens = new WeakMap<object, number>();
let nextToken = 0;

/** Include payment addresses and provider generation, including away-and-back. */
export function walletSessionKey(session: WalletSession): string {
  const token = session.sessionToken;
  if (token && !tokens.has(token)) tokens.set(token, ++nextToken);
  return JSON.stringify([session.isConnected, session.connectedChain, session.networkId, session.address, session.stakeAddress, session.addresses, token ? tokens.get(token) : 0]);
}
