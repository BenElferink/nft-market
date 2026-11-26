import { chainFromAddress, type ChainId } from "@aggro/types";
import { readAppNetwork } from "@aggro/tx";
import { cardanoBech32ToHex, enterpriseAddressFrom, stakeAddressFrom } from "@/lib/cardano-address";
import { sanitizeAddress } from "@/lib/sanitize";

/** The canonical wallet address a `/wallet/<chain>/<address>` URL names, or null when it is malformed or on another chain/network. */
export function walletRouteAddress(raw: string, chain: ChainId): string | null {
  let decoded: string;
  try { decoded = decodeURIComponent(raw); } catch { return null; }
  const address = sanitizeAddress(decoded);
  if (!address || chainFromAddress(address) !== chain) return null;
  if (chain !== "cardano") return address;
  if (decoded !== address) return null;
  try {
    const hex = cardanoBech32ToHex(address), header = Number.parseInt(hex.slice(0, 2), 16), kind = header >> 4;
    if ((header & 15) !== (readAppNetwork() === "mainnet" ? 1 : 0)) return null;
    if (kind === 14) return hex.length === 58 && stakeAddressFrom(address) ? address.toLowerCase() : null;
    if (![0, 2, 4, 6].includes(kind) || !enterpriseAddressFrom(address)) return null;
    if (kind === 6 ? hex.length !== 58 : kind !== 4 && hex.length !== 114) return null;
    if (kind === 4) {
      // Validate only the existing pointer bytes. A pointer is never resolved
      // into an invented stake key or used as transaction authority here.
      let offset = 58;
      for (const [limit, groups] of [[0xffffffff, 5], [0xffff, 3], [0xffff, 3]] as const) {
        let value = 0, count = 0, byte = 0;
        do {
          if (offset >= hex.length || ++count > groups) return null;
          byte = Number.parseInt(hex.slice(offset, offset + 2), 16); offset += 2;
          if (count === 1 && byte === 0x80) return null;
          value = value * 128 + (byte & 0x7f);
          if (value > limit) return null;
        } while (byte & 0x80);
      }
      if (offset !== hex.length) return null;
    }
    return address.toLowerCase();
  } catch { return null; }
}
