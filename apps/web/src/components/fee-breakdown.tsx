import { formatAda, payoutSum } from "@aggro/tx";
import {buyDebitEscrowContribution} from "@/lib/escrow-debit";
import type { Payout, TxIntent } from "@aggro/types";
import { UsdHint } from "@/components/ada-usd";
import { orderReviews, ORDER_FINANCIAL_LABELS } from "@/lib/order-review";
import { VenueBadge } from "@/components/venue-badge";
import { NativeAssets } from "@/components/native-assets";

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
  const locked = intent.kind === "buy" ? buyDebitEscrowContribution(intent) : 0n;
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
  const groups = combine || (intent.build?.action === "buy" || intent.build?.action === "unlist") && intent.build.listings.length > 1 || intent.build?.action === "accept-offer" && Boolean(intent.build.listing||intent.build.sourceOrder) ? orderReviews(intent) : [];
  const groupedLabels = new Set([...ORDER_FINANCIAL_LABELS, ...groups.flatMap(group => group.rows.map(row => row.label))]);
  if (intent.build?.action === "unlist") groupedLabels.add("Asks");
  const transactionRows = groups.length ? rows.filter(row => !groupedLabels.has(row.label)) : rows;
  const body = (
    <>
      {intent.payouts.some(payout => payout.assets?.length) ? <div className="mb-3 min-w-0 space-y-3" data-testid="native-transfers">
        <p className="font-medium">Native asset transfers</p>
        {intent.payouts.filter(payout => payout.assets?.length).map((payout, index) => <section key={`${payout.address}-${payout.label}-${index}`} className="min-w-0 space-y-1" data-side={sideOf(payout)}>
          <p className="text-xs font-medium">{payout.label ?? "Output"}</p>
          <NativeAssets assets={payout.assets!} />
          {payout.address ? <p className="break-all text-xs text-muted">To: {payout.address}</p> : null}
        </section>)}
      </div> : null}
      {groups.length ? <div className="space-y-3" data-testid="order-reviews">
        {groups.map(group => <section key={group.key} data-testid="order-review" data-source={group.key} className="min-w-0 space-y-2 border-b border-border pb-3">
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-2"><h3 className="min-w-0 break-words font-medium">{group.name}</h3><VenueBadge venue={group.venue} chain={intent.chain} size="s" /></div>
          <p className="break-all text-xs text-muted">Source: {group.key}</p>
          {group.unit ? <p className="break-all text-xs text-muted">{group.unitLabel ?? "Asset"}: {group.unit}</p> : group.unitLabel ? <p className="break-all text-xs text-muted">{group.unitLabel}</p> : null}
          <ul className="space-y-1">{group.rows.map((payout, index) => <li key={`${payout.label}-${index}`} data-side={sideOf(payout)} className="flex min-w-0 flex-wrap justify-between gap-x-3 gap-y-1 text-muted"><span className="min-w-0 break-words">{payout.label}</span><span className="shrink-0 tabular">{formatAda(payout.lovelace, intent.chain)}</span></li>)}</ul>
        </section>)}
      </div> : null}
      <ul className={collapsible ? "mt-3 space-y-1" : "space-y-1"}>
        {transactionRows.map((row, index) => (
          <li
            key={`${row.label}-${index}`}
            data-side={row.side}
            className="flex min-w-0 flex-wrap justify-between gap-x-3 gap-y-1 text-muted"
          >
            <span className="min-w-0 break-words">{row.label}</span>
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
