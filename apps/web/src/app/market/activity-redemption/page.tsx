import { CnftActivityRedemptionActions } from "@/components/cnft-activity-redemption-actions";
import { PageIntro } from "@/components/page-intro";

export const metadata = {
  title: "Activity redemptions | Aggro",
  robots: { index: false, follow: true },
};

export default function ActivityRedemptionPage() {
  return <div className="mx-auto w-full max-w-3xl space-y-6">
    <PageIntro title="Activity redemptions">
      Discover existing CNFT Activity escrows and return rewards and source
      remainders to their original owners. Review each selected owner and the
      current counter before using your wallet to fund a redemption.
    </PageIntro>
    <CnftActivityRedemptionActions />
  </div>;
}
