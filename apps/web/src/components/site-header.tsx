"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState } from "react";
import { NavDrawerLink, NavLink } from "@/components/nav-link";
import { BurgerGlyph } from "@/components/brand-marks";
import { Drawer } from "@/components/drawer";
import { Wordmark } from "@/components/wordmark";
import { ThemeToggle } from "@/components/theme-toggle";
import { WalletButton } from "@/components/wallet-button";
import { CartLink } from "@/lib/cart";
import { NAV } from "@/lib/nav";
import { GlobalSearch } from "@/components/global-search";
import { ActivityToggle } from "@/components/activity-drawer";
import { useClientReady } from "@/lib/use-client-ready";

function navActive(pathname: string, href: string) {
  return href === "/" ? pathname === "/" : pathname.startsWith(href);
}

export function SiteHeader() {
  const ready = useClientReady();
  const pathname = usePathname();
  const [seenPathname, setSeenPathname] = useState(pathname);
  const [open, setOpen] = useState(false);

  if (pathname !== seenPathname) {
    setSeenPathname(pathname);
    setOpen(false);
  }

  return (
    <header data-ready={ready ? "true" : "false"} className="site-header bg-[var(--glass)] backdrop-blur-2xl backdrop-saturate-150">
      <div className="mx-auto flex max-w-7xl items-center gap-3 px-4 py-2.5">
        <Link href="/" prefetch className="nav-link shrink-0">
          <Wordmark />
        </Link>

        <nav className="hidden items-center gap-0.5 text-sm lg:flex">
          {NAV.map((item) => (
            <NavLink key={item.href} href={item.href} active={navActive(pathname, item.href)}>
              {item.label}
            </NavLink>
          ))}
          <ActivityToggle className="rounded-full px-3 py-1.5 text-sm text-muted hover:text-foreground" />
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
            {NAV.map((item) => (
              <NavDrawerLink
                key={item.href}
                href={item.href}
                active={navActive(pathname, item.href)}
                onClick={() => setOpen(false)}
              >
                {item.label}
              </NavDrawerLink>
            ))}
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
