"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState } from "react";
import { BurgerGlyph } from "@/components/brand-marks";
import { Drawer } from "@/components/drawer";
import { Wordmark } from "@/components/wordmark";
import { ThemeToggle } from "@/components/theme-toggle";
import { WalletButton } from "@/components/wallet-button";
import { CartLink } from "@/lib/cart";
import { NAV } from "@/lib/nav";
import { GlobalSearch } from "@/components/global-search";
import { ActivityToggle } from "@/components/activity-drawer";

function navActive(pathname: string, href: string) {
  return href === "/" ? pathname === "/" : pathname.startsWith(href);
}

export function SiteHeader() {
  const pathname = usePathname();
  const [open, setOpen] = useState(false);
  const [seenPath, setSeenPath] = useState(pathname);
  if (seenPath !== pathname) {
    setSeenPath(pathname);
    setOpen(false);
  }

  return (
    <header className="site-header bg-[var(--glass)] backdrop-blur-2xl backdrop-saturate-150">
      <div className="mx-auto flex max-w-7xl items-center gap-3 px-4 py-2.5">
        <Link href="/" className="shrink-0">
          <Wordmark />
        </Link>

        <nav className="hidden items-center gap-0.5 text-sm lg:flex">
          {NAV.map((item) => {
            const active = navActive(pathname, item.href);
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
        <GlobalSearch className="relative hidden min-w-0 flex-1 lg:block lg:max-w-md" />
        <div className="ml-auto hidden items-center gap-1.5 lg:flex">
          <CartLink />
          <ThemeToggle />
          <WalletButton />
        </div>
        <button
          type="button"
          className="btn-ghost ml-auto inline-flex h-10 w-10 shrink-0 items-center justify-center p-0 lg:hidden"
          aria-expanded={open}
          aria-label="Menu"
          onClick={() => setOpen((value) => !value)}
        >
          <BurgerGlyph />
        </button>
      </div>
      <Drawer
        open={open}
        onClose={() => setOpen(false)}
        title="Menu"
        testId="site-menu"
      >
        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center gap-2">
            <CartLink onOpen={() => setOpen(false)} />
            <ThemeToggle />
            <WalletButton />
          </div>
          <nav className="flex flex-col gap-1">
            {NAV.map((item) => {
              const active = navActive(pathname, item.href);
              return (
                <Link
                  key={item.href}
                  href={item.href}
                  className={`rounded-lg px-3 py-2 text-sm ${
                    active
                      ? "bg-[var(--glass-strong)] text-foreground"
                      : "hover:bg-card"
                  }`}
                >
                  {item.label}
                </Link>
              );
            })}
            <ActivityToggle
              className="rounded-lg px-3 py-2 text-left text-sm hover:bg-card"
              onClick={() => setOpen(false)}
            />
          </nav>
          <GlobalSearch className="relative w-full" />
        </div>
      </Drawer>
    </header>
  );
}
