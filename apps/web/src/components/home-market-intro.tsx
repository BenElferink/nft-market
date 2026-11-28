import { SITE_HEADLINE } from "@aggro/types";
import { SiteActions } from "@/components/wordmark";
import { ChainCoverage } from "@/components/site-about";
import { MarketHeartbeat } from "@/components/market-heartbeat";

/** A compact identity line leaves the opening screen to market activity. */
export function HomeMarketIntro() {
  return <div className="market-intro" data-testid="market-intro">
    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">{SITE_HEADLINE}</h1>
      <SiteActions showSuffix={false} className="text-sm font-medium" />
      <span className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted" data-testid="market-chains"><ChainCoverage /></span>
    </div>
    <MarketHeartbeat />
  </div>;
}
