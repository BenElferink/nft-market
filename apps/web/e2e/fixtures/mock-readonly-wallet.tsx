"use client";
// Copied into the disposable QA app only. No extension SDK or signature exists.
import { useEffect, useState, type ReactNode } from "react";
import { cardanoHexToBech32 } from "../../../../packages/tx/src/address";
import { MockWalletSession, WalletSessionContext, useWalletSession } from "../../src/components/wallet-session";
export * from "../../src/components/wallet-session";
const roles = ["guest", "stake", "other", "payment", "wrong-network"] as const;
type Role = typeof roles[number];
async function forbidden(): Promise<never> {
  await fetch(`${process.env.NEXT_PUBLIC_API_URL}/transactions/readonly-fixture-forbidden`, { method: "POST" });
  throw Error("Read-only fixture forbids every signing and submission operation.");
}
function Bridge({ children, change }: { children: ReactNode; change: (role: Role) => void }) {
  const session = useWalletSession();
  return <WalletSessionContext.Provider value={{ ...session, displayName: "Synthetic read-only session", openConnect: () => change("stake"), disconnect: () => change("guest") }}>{children}</WalletSessionContext.Provider>;
}
export function WalletSessionProvider({ children }: { children: ReactNode; restoreWallet?: boolean }) {
  const [role, setRole] = useState<Role>("guest");
  function change(next: Role) { localStorage.setItem("aggro_readonly_role", next); setRole(next); }
  useEffect(() => {
    const read = () => {
      const value = localStorage.getItem("aggro_readonly_role");
      setRole(roles.find(role => role === value) ?? "guest");
    };
    read();window.addEventListener("aggro-readonly-role", read);
    return () => window.removeEventListener("aggro-readonly-role", read);
  }, []);
  const address = role === "guest" ? null : cardanoHexToBech32(role === "payment" ? "61" + "12".repeat(28) : (role === "wrong-network" ? "00" : "01") + (role === "other" ? "56".repeat(28) + "78".repeat(28) : "12".repeat(28) + "34".repeat(28)))!;
  return <MockWalletSession address={address} chain={address ? "cardano" : null} networkId={role === "wrong-network" ? 0 : 1}
    signPayload={forbidden} submitIntent={forbidden} submitRegistry={forbidden}
    discoverHolderHints={async () => []}>
    <Bridge change={change}>{children}</Bridge>
  </MockWalletSession>;
}
