import type { ChainId } from "@aggro/types";

export function venueBadgeShowsChainStyle(
  filterChain: ChainId | undefined,
  session: { isConnected: boolean; connectedChain: ChainId | null },
): boolean {
  if (!session.isConnected || !session.connectedChain) return true;
  return filterChain !== session.connectedChain;
}
