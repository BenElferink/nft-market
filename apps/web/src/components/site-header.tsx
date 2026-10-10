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
import { Button } from "@/components/ui/button";

function navActive(pathname: string, href: string) {
  return href === "/" ? pathname === "/" : pathname.startsWith(href);
}

export function SiteHeader() {
  const pathname = usePathname();
  const [seenPathname, setSeenPathname] = useState(pathname);
  const [open, setOpen] = useState(false);

  if (pathname !== seenPathname) {
    setSeenPathname(pathname);
    setOpen(false);
  }

  return (
    <header className="site-header bg-[var(--glass)] backdrop-blur-2xl backdrop-saturate-150">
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
        <div className="header-actions ml-auto hidden items-center gap-1.5 lg:flex">
          <CartLink />
          <ThemeToggle />
          <WalletButton />
        </div>
        <Button
          type="button"
          variant="secondary"
          size="icon"
          className="ml-auto lg:hidden"
          aria-expanded={open}
          aria-label="Menu"
          onClick={() => setOpen((value) => !value)}
        >
          <BurgerGlyph />
        </Button>
      </div>
      <Drawer
        open={open}
        onClose={() => setOpen(false)}
        title="Menu"
        testId="site-menu"
      >
        <div className="flex flex-col gap-4">
          <div className="header-actions flex flex-wrap items-center">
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
