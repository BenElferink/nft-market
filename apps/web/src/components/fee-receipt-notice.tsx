import { marketProfileById, type TxIntent } from "@aggro/types";

/** Receipt terms accompany every review surface for a charged legacy buy. */
export function FeeReceiptNotice({ intent }: { intent: TxIntent }) {
  const build = intent.build;
  const profile = build?.action === "buy" && build.listings.length === 1
    ? marketProfileById(build.listings[0].marketProfile ?? "") : null;
  if (!intent.aggroService || profile?.language !== "PlutusV1" || !["jpg-legacy-buysell", "jpg-legacy-offers", "genesis-v2", "genesis-v3", "flipr-v1", "flipr-v2"].includes(profile.id)) return null;
  return <p data-testid="fee-receipt-notice" className="break-words text-sm text-muted">This purchase leaves a persistent Aggro fee receipt with your NFT. Other wallets may display it. The receipt cannot be burned with your wallet signature alone.</p>;
}
