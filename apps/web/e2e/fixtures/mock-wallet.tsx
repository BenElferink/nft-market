"use client";
// Installed only in a disposable source snapshot by run.mjs. Standard dev/build
// never imports it. All actions end at loopback __qa endpoints without an SDK.
import { useEffect, useState, type ReactNode } from "react";
import { SERVICE_ADDRESS, SERVICE_STAKE_KEY } from "@aggro/types";
import {
  MockWalletSession,
  WalletSessionContext,
  useWalletSession,
  type WalletSession,
} from "../../src/components/wallet-session";
import { cardanoHexToBech32 } from "../../../../packages/tx/src/address";
import { rememberPending } from "../../src/lib/pending-transaction";
export * from "../../src/components/wallet-session";
type Role =
  "guest" | "buyer" | "owner" | "holder" | "wrong-network" | "no-proof";
const api = process.env.NEXT_PUBLIC_API_URL!;
const hash = "7".repeat(64);
async function post(path: string, body: unknown) {
  return (
    await fetch(`${api}/__qa/${path}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    })
  ).json();
}
function Bridge({
  children,
  connect,
  disconnect,
}: {
  children: ReactNode;
  connect: () => void;
  disconnect: () => void;
}) {
  const session = useWalletSession();
  return (
    <WalletSessionContext.Provider
      value={{
        ...session,
        displayName: session.isConnected ? "QA wallet" : null,
        openConnect: connect,
        disconnect,
      }}
    >
      {children}
    </WalletSessionContext.Provider>
  );
}
export function WalletSessionProvider({
  children,
}: {
  children: ReactNode;
  restoreWallet?: boolean;
}) {
  const [role, setRole] = useState<Role>("guest");
  useEffect(() => {
    const read = () => {
      const next = (localStorage.getItem("aggro_qa_role") ?? "guest") as Role;
      document.documentElement.dataset.qaRole = next;
      setRole(next);
    };
    read();
    window.addEventListener("aggro-qa-role", read);
    return () => window.removeEventListener("aggro-qa-role", read);
  }, []);
  const owner = role === "owner",
    address =
      role === "guest"
        ? null
        : owner
          ? SERVICE_ADDRESS
          : cardanoHexToBech32(
              (role === "wrong-network" ? "00" : "01") +
                "12".repeat(28) +
                "34".repeat(28),
            )!;
  const submitIntent: WalletSession["submitIntent"] = async (intent) => {
    if (!address) return { status: "need-wallet" };
    const result = await post("submit", {
      action: intent.build?.action ?? intent.kind,
    });
    if (result.status === "pending")
      rememberPending({
        kind: "market",
        wallet: address,
        hash,
        request: { intent, cbor: "00", bodyHash: hash, witnesses: "00" },
      });
    return result;
  };
  return (
    <MockWalletSession
      address={address}
      stakeAddress={owner ? SERVICE_STAKE_KEY : null}
      chain={address ? "cardano" : null}
      networkId={role === "wrong-network" ? 0 : 1}
      heldUnits={
        role === "holder"
          ? ["a".repeat(56) + "416c706861", "a".repeat(56) + "48656c64"]
          : []
      }
      submitIntent={submitIntent}
      submitRegistry={async () => {
        throw Error("QA registry signing is disabled.");
      }}
      signPayload={async () => post("proof", {})}
      signLoyaltyData={
        role === "no-proof" ? undefined : async () => post("proof", {})
      }
      discoverHolderHints={async () => [
        {
          outRef: { txHash: hash, index: 0 },
          unit:
            "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164" + "01",
          address: address!,
        },
      ]}
    >
      <Bridge
        connect={() => {
          localStorage.setItem("aggro_qa_role", "buyer");
          setRole("buyer");
        }}
        disconnect={() => {
          localStorage.setItem("aggro_qa_role", "guest");
          setRole("guest");
        }}
      >
        {children}
      </Bridge>
    </MockWalletSession>
  );
}
