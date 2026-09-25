export { walletPath } from "@aggro/types";

export function shortAddr(addr: string): string {
  if (addr.length < 16) return addr;
  return `${addr.slice(0, 8)}…${addr.slice(-6)}`;
}
