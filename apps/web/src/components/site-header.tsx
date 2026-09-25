"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState } from "react";
import { Wordmark } from "@/components/wordmark";
import { ThemeToggle } from "@/components/theme-toggle";
import { WalletButton } from "@/components/wallet-button";
import { CartLink } from "@/lib/cart";
import { NAV } from "@/lib/nav";
import { GlobalSearch } from "@/components/global-search";
import { ActivityToggle } from "@/components/activity-drawer";

export function SiteHeader() {
  const pathname = usePathname();
  const [open, setOpen] = useState(false);

  return (
    <header className="site-header bg-[var(--glass)] backdrop-blur-2xl backdrop-saturate-150">
      <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-3 px-4 py-2.5 md:flex-nowrap md:gap-4">
        <Link href="/" className="shrink-0" onClick={() => setOpen(false)}>
          <Wordmark />
        </Link>

        <nav className="hidden items-center gap-0.5 text-sm md:flex">
          {NAV.map((item) => {
            const active =
              item.href === "/"
                ? pathname === "/"
                : pathname.startsWith(item.href);
            return (
              <Link
                key={item.href}
                href={item.href}
                className={`rounded-full px-3 py-1.5 transition-colors ${
                  active
                    ? "bg-[var(--glass-strong)] text-foreground shadow-[inset_0_1px_0_var(--glass-shine)]"
                    : "text-muted hover:text-foreground"
                }`}
              >
                {item.label}
              </Link>
            );
          })}
          <ActivityToggle className="rounded-full px-3 py-1.5 text-sm text-muted transition-colors hover:text-foreground" />
        </nav>
        <GlobalSearch />
        <div className="ml-auto flex items-center gap-1.5">
          <CartLink />
          <ThemeToggle />
          <WalletButton />
          <button
            type="button"
            className="btn-ghost px-3 py-1.5 text-sm md:hidden"
            aria-expanded={open}
            aria-label="Menu"
            onClick={() => setOpen((v) => !v)}
          >
            Menu
          </button>
        </div>
      </div>
      {open ? (
        <nav className="animate-pop border-t border-border px-4 py-3 md:hidden">
          <div className="flex flex-col gap-1">
            {NAV.map((item) => (
              <Link
                key={item.href}
                href={item.href}
                className="rounded-lg px-3 py-2 text-sm hover:bg-card"
                onClick={() => setOpen(false)}
              >
                {item.label}
              </Link>
            ))}
            <ActivityToggle className="rounded-lg px-3 py-2 text-left text-sm hover:bg-card" />
          </div>
        </nav>
      ) : null}
    </header>
  );
}
