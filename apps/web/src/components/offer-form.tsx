"use client";

import { useMemo, useState } from "react";
import type { ChainId } from "@aggro/types";
import { chainCurrencySymbol } from "@aggro/types";
import { offerIntent, type SaleRoyalty } from "@aggro/tx";
import { identitySameAccount, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { parseAdaAmount } from "@/lib/sanitize";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { useWalletSession } from "@/components/wallet-session";

export function OfferForm({
  policyId,
  assetName,
  assetLabel,
  ownerAddress,
  sellerAddress,
  royalty,
  chain,
  quantity,
  disabled = false,
  disabledReason,
}: {
  policyId: string;
  assetName?: string;
  assetLabel?: string;
  ownerAddress?: string;
  sellerAddress?: string;
  royalty?: SaleRoyalty;
  chain?: ChainId;
  quantity?: string;
  disabled?: boolean;
  disabledReason?: string;
}) {
  const session = useWalletSession();
  const networkError = connectedNetworkError(session);
  const isAsset = Boolean(assetName);
  const isOwner = Boolean(ownerAddress && identitySameAccount(sessionIdentity(session), ownerAddress));
  const [ada, setAda] = useState("");
  const [open, setOpen] = useState(false);
  const parsed = parseAdaAmount(ada);
  const lovelace = "lovelace" in parsed ? parsed.lovelace : 0n;
  const intent = useMemo(() => {
    if (disabled || isOwner || lovelace <= 0n) return null;
    try {
      return offerIntent(
        lovelace.toString(),
        isAsset && assetName
          ? { kind: "asset", policyId, assetName, name: assetLabel }
          : { kind: "collection", policyId },
        {
          offeror: session.address ?? undefined,
          ownerAddress,
          sellerAddress: sellerAddress || ownerAddress,
          royalty,
          chain,
          quantity,
        },
      );
    } catch {
      return null;
    }
  }, [
    disabled,
    isOwner,
    lovelace,
    isAsset,
    assetName,
    policyId,
    assetLabel,
    session.address,
    ownerAddress,
    sellerAddress,
    royalty,
    chain,
    quantity,
  ]);
  const canReview = !disabled && !networkError && "lovelace" in parsed && intent !== null;

  if (isOwner) {
    return null;
  }

  return (
    <>
      <form
        data-testid="offer-form"
        className="glass rounded-2xl p-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (!canReview) return;
          setOpen(true);
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-semibold tracking-tight">Make an offer</h2>
        </div>
        <div className="mt-3 flex items-center gap-3">
          <span className="shrink-0 text-sm text-muted" aria-hidden="true">
            {chainCurrencySymbol(chain)}
          </span>
          <input
            aria-label="Amount"
            className="min-w-0 flex-1 rounded-2xl border border-border bg-background/50 px-3 py-2 outline-none"
            value={ada}
            onChange={(event) => setAda(event.target.value)}
            inputMode="decimal"
            disabled={disabled}
          />
          <button
            type="submit"
            className="btn-primary shrink-0 px-4 py-2 text-sm"
            disabled={!canReview}
            title={networkError ?? (disabled ? disabledReason : undefined)}
          >
            Offer
          </button>
        </div>
        {networkError ? <p role="alert" className="mt-1 text-sm text-danger">{networkError}</p> : null}
        {disabled && disabledReason ? (
          <p className="mt-1 text-sm text-muted" data-testid="offer-disabled-reason">
            {disabledReason}
          </p>
        ) : null}
        {"error" in parsed && !disabled ? <p className="mt-1 text-sm text-danger">{parsed.error}</p> : null}
      </form>
      <TxConfirmDrawer
        open={open && Boolean(intent)}
        onClose={() => setOpen(false)}
        intent={intent}
        confirmLabel="Confirm offer"
      />
    </>
  );
}
