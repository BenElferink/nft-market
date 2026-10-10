"use client";

import { useState } from "react";
import type { TxIntent } from "@aggro/types";
import { Drawer } from "@/components/drawer";
import { FeeBreakdown } from "@/components/fee-breakdown";
import { useToast } from "@/components/toast";
import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";
import { hideIntentListings } from "@/lib/spent-listings";

function checkoutNotes(notes: string[]): string[] {
  return notes.filter((note) => !/third-party/i.test(note) && !/redeemer/i.test(note));
}

function ConfirmBody({ intent }: { intent: TxIntent }) {
  const notes = checkoutNotes(intent.notes);
  return (
    <div className="space-y-3">
      <p className="text-sm text-muted">{intent.description}</p>
      <FeeBreakdown intent={intent} collapsible={false} />
      {notes.length ? (
        <ul data-testid="tx-confirm-notes" className="space-y-1 text-sm text-muted">
          {notes.map((note) => (
            <li key={note}>{note}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

export function TxConfirmDrawer({
  open,
  onClose,
  intent,
  confirmLabel,
}: {
  open: boolean;
  onClose: () => void;
  intent: TxIntent | null;
  confirmLabel: string;
}) {
  const session = useWalletSession();
  const toast = useToast();
  const networkError = connectedNetworkError(session);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function confirm() {
    if (!intent || busy) return;
    setError(null);
    setBusy(true);
    try {
      const result = await session.submitIntent(intent);
      if (result.status === "need-wallet") {
        session.openConnect({ chain: "cardano" });
        return;
      }
      if (result.status === "error") {
        setError(result.message);
        toast.error(result.message);
        return;
      }
      toast.ok(result.message);
      hideIntentListings(intent);
      onClose();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open && Boolean(intent)}
      onClose={() => {
        if (busy) return;
        setError(null);
        onClose();
      }}
      title={confirmLabel}
      kicker="Review"
      testId="tx-confirm-drawer"
      footer={
        <div className="space-y-3">
          {networkError || error ? (
            <p data-testid="tx-confirm-error" className="text-sm text-danger" role="alert">
              {networkError ?? error}
            </p>
          ) : null}
          <button
            type="button"
            data-testid="tx-confirm"
            className="btn-primary w-full rounded-full px-4 py-2.5 text-sm"
            disabled={busy || Boolean(networkError)}
            onClick={() => {
              void confirm();
            }}
          >
            {busy ? "Working…" : confirmLabel}
          </button>
        </div>
      }
    >
      {intent ? <ConfirmBody intent={intent} /> : null}
    </Drawer>
  );
}
