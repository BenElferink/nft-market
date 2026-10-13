import Link from "next/link";
import { SITE_BLURB, SITE_HEADLINE } from "@aggro/types";
import { SiteHeader } from "@/components/site-header";
import { FooterPro } from "@/components/pro-tag";
import { SiteActions } from "@/components/wordmark";
import { NAV } from "@/lib/nav";
import { TradingStatus } from "@/components/trading-status";

export function Shell({ children }: { children: React.ReactNode }) {
  return (
    <>
      <SiteHeader />
      <main className="mx-auto w-full max-w-7xl flex-1 px-4 py-6">
        <TradingStatus />
        {children}
      </main>
      <footer className="border-t border-border bg-[var(--glass)] px-4 py-8 backdrop-blur-xl">
        <div className="mx-auto flex max-w-7xl flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <p className="text-sm font-semibold tracking-tight">
              Aggro<FooterPro />
            </p>
            <p className="mt-1 text-xs text-muted">
              {SITE_HEADLINE} <SiteActions />
              <br />
              {SITE_BLURB}
            </p>
          </div>
          <nav className="flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted">
            {NAV.map((item) => (
              <Link
                key={item.href}
                href={item.href}
                prefetch
                className="nav-link hover:text-foreground"
              >
                {item.label}
              </Link>
            ))}
          </nav>
        </div>
      </footer>
    </>
  );
}
