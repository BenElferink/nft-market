import { formatAda, payoutSum, escrowContribution } from "@aggro/tx";
import type { Payout, TxIntent } from "@aggro/types";
import { UsdHint } from "@/components/ada-usd";

type PayoutSide = NonNullable<Payout["side"]>;

export type BreakdownRow = {
  label: string;
  value: string;
  side: PayoutSide;
};

function sideOf(payout: Payout): PayoutSide {
  return payout.side ?? "debit";
}

export function breakdownLines(
  intent: TxIntent,
  networkFeeLovelace?: string,
  opts?: { combine?: boolean },
): {
  rows: BreakdownRow[];
  total: bigint;
  received: bigint;
  networkPending: boolean;
} {
  const money = (amount: bigint | string) => formatAda(amount, intent.chain);
  const rows: BreakdownRow[] = [];
  let sellers = 0n;
  let royalties = 0n;
  let sellerSide: PayoutSide = "debit";
  let royaltySide: PayoutSide = "debit";
  const rest: BreakdownRow[] = [];

  for (const payout of intent.payouts) {
    const amount = BigInt(payout.lovelace);
    const side = sideOf(payout);
    const label = payout.label ?? "Output";
    if (opts?.combine && label === "Seller") {
      sellers += amount;
      sellerSide = side;
      continue;
    }
    if (opts?.combine && label === "Collection royalties") {
      royalties += amount;
      royaltySide = side;
      continue;
    }
    rest.push({ label, value: money(amount), side });
  }
  if (opts?.combine) {
    if (sellers > 0n) {
      rows.push({ label: "Sellers", value: money(sellers), side: sellerSide });
    }
    if (royalties > 0n) {
      rows.push({
        label: "Collections royalties",
        value: money(royalties),
        side: royaltySide,
      });
    }
  }
  rows.push(...rest);
  const locked = intent.kind === "buy" ? escrowContribution(intent) : 0n;
  let total = payoutSum(intent.payouts) - locked;
  if (total < 0n) throw new Error("Order funding differs from its confirmed terms.");
  if (locked > 0n) rows.push({ label: "ADA already locked in the order", value: money(locked), side: "info" });
  const received = payoutSum(intent.payouts, "credit");
  if (networkFeeLovelace) {
    const amount = BigInt(networkFeeLovelace);
    total += amount;
    rows.push({ label: "Network fee", value: money(amount), side: "debit" });
  }

  return { rows, total, received, networkPending: !networkFeeLovelace };
}

export function FeeBreakdown({
  intent,
  networkFeeLovelace,
  open = false,
  collapsible = true,
  combine = false,
}: {
  intent: TxIntent;
  networkFeeLovelace?: string;
  open?: boolean;
  collapsible?: boolean;
  combine?: boolean;
}) {
  const { rows, total, received, networkPending } = breakdownLines(intent, networkFeeLovelace, {
    combine,
  });
  const body = (
    <>
      <ul className={collapsible ? "mt-3 space-y-1" : "space-y-1"}>
        {rows.map((row, index) => (
          <li
            key={`${row.label}-${index}`}
            data-side={row.side}
            className="flex justify-between gap-4 text-muted"
          >
            <span className="truncate">{row.label}</span>
            <span className="shrink-0 tabular">{row.value}</span>
          </li>
        ))}
        {received > 0n ? (
          <li
            data-testid="tx-breakdown-receive"
            className="mt-2 flex justify-between gap-4 border-t border-border pt-2 font-semibold tracking-tight"
          >
            <span>You receive</span>
            <span className="tabular">{formatAda(received, intent.chain)}</span>
          </li>
        ) : null}
        <li
          data-testid="tx-breakdown-total"
          className={`flex justify-between gap-4 font-semibold tracking-tight ${
            received > 0n ? "mt-1" : "mt-2 border-t border-border pt-2"
          }`}
        >
          <span>Total</span>
          <span className="flex items-baseline gap-x-1.5 tabular">
            <span>{formatAda(total, intent.chain)}</span>
            <UsdHint lovelace={total.toString()} />
          </span>
        </li>
      </ul>
      {networkPending ? (
        <p className="mt-2 text-xs text-muted">Plus network fee, estimated by the wallet on sign.</p>
      ) : null}
    </>
  );

  if (!collapsible) {
    return (
      <div data-testid="fee-breakdown" className="surface-inset p-3 text-sm">
        <p className="font-semibold tracking-tight">Transaction breakdown</p>
        <div className="mt-3">{body}</div>
      </div>
    );
  }

  return (
    <details data-testid="fee-breakdown" className="surface-inset p-3 text-sm" open={open}>
      <summary className="cursor-pointer list-none font-semibold tracking-tight">
        Transaction breakdown • {intent.description}
      </summary>
      {body}
    </details>
  );
}
