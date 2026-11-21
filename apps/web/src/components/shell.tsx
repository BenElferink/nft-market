import { Badge } from "@/components/badge";
import Link from "next/link";
import { SITE_BLURB } from "@aggro/types";
import { SiteHeader } from "@/components/site-header";
import { Wordmark, SiteActions } from "@/components/wordmark";
import { NAV, PERSONAL_NAV } from "@/lib/nav";
import { ChainMark, XGlyph } from "@/components/brand-marks";
import { IconLink } from "@/components/ui/button";
import { TradingStatus } from "@/components/trading-status";

// Desktop footer keeps two rows: Market · Collections · Favorites, then Protocol · Fee benefits.
const FOOTER_DESKTOP_ORDER: Record<string, string> = {
  "/": "lg:order-1",
  "/collections": "lg:order-2",
  "/favorites": "lg:order-3",
  "/protocol": "lg:order-4",
  "/discounts": "lg:order-5",
};

export function Shell({ children }: { children: React.ReactNode }) {
  return (
    <>
      <a href="#main-content" className="skip-link">Skip to content</a>
      <SiteHeader />
      <main id="main-content" tabIndex={-1} className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 outline-none">
        <TradingStatus />
        {children}
      </main>
      <footer className="site-footer border-t border-border px-4 py-8">
        <div className="mx-auto grid max-w-7xl gap-6 sm:grid-cols-[minmax(0,1fr)_auto]">
          <div>
          <div className="flex items-center gap-3">
            <Link href="/" prefetch className="nav-link inline-flex min-h-11 items-center" aria-label="Aggro PRO home">
              <Wordmark />
            </Link>
            <IconLink href="https://x.com/aggro_pro" label="Aggro on X (@aggro_pro)" title="Follow @aggro_pro on X" target="_blank" rel="noopener noreferrer">
              <XGlyph className="size-4" />
            </IconLink>
          </div>
          <p className="mt-2 text-sm font-medium">One feed. <SiteActions /></p>
          <p className="mt-2 max-w-sm text-xs leading-relaxed text-muted">{SITE_BLURB}</p>
          </div>
          <nav aria-label="Footer" className="grid grid-cols-2 content-start gap-x-3 text-sm text-muted lg:grid-cols-3">
            {[...NAV, ...PERSONAL_NAV].map((item) => (
              <Link
                key={item.href}
                href={item.href}
                prefetch
                className={`nav-link inline-flex min-h-11 items-center gap-2 rounded-[var(--radius-control)] px-3 py-2 hover:text-foreground ${FOOTER_DESKTOP_ORDER[item.href] ?? ""}`}
              >
                <item.icon className="size-4 shrink-0" aria-hidden="true" />
                {item.label}
              </Link>
            ))}
          </nav>
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2 border-t border-border pt-4 text-xs text-muted sm:col-span-2">
            <span className="inline-flex items-center gap-2"><ChainMark chain="cardano" className="size-4" />Cardano</span>
            <span className="inline-flex items-center gap-2"><ChainMark chain="midnight" className="size-4" />Midnight <Badge size="s">Coming soon</Badge></span>
            <span className="sm:ml-auto">Your wallet. Your assets.</span>
          </div>
        </div>
      </footer>
    </>
  );
}
