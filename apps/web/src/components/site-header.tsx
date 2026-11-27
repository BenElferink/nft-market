"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useRef, useState } from "react";
import {
  Info,
  Menu,
  Search,
  SlidersHorizontal,
} from "lucide-react";
import { NavDrawerExternalLink, NavDrawerLink, NavLink } from "@/components/nav-link";
import { Drawer } from "@/components/drawer";
import { Wordmark } from "@/components/wordmark";
import { ThemeToggle } from "@/components/theme-toggle";
import { WalletButton } from "@/components/wallet-button";
import { CartLink } from "@/lib/cart";
import { ABOUT_LINKS, HEADER_NAV, SOCIAL_X, MENU_NAV_AFTER_ACTIVITY, MENU_NAV_BEFORE_ACTIVITY } from "@/lib/nav";
import { ChainCoverage } from "@/components/site-about";
import { GlobalSearch } from "@/components/global-search";
import { ActivityToggle } from "@/components/activity-drawer";
import { useClientReady } from "@/lib/use-client-ready";
import { AppearanceSwitch } from "@/components/appearance";
import { IconButton } from "@/components/ui/button";
import { InfoTooltip } from "@/components/ui/info-tooltip";

function navActive(pathname: string, href: string) {
  return href === "/" ? pathname === "/" : pathname.startsWith(href);
}

export function SiteHeader() {
  const ready = useClientReady();
  const pathname = usePathname();
  const [seenPathname, setSeenPathname] = useState(pathname);
  const [open, setOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const menuRef = useRef<HTMLButtonElement>(null);
  const searchRef = useRef<HTMLButtonElement>(null);

  if (pathname !== seenPathname) {
    setSeenPathname(pathname);
    setOpen(false);
    setSearchOpen(false);
  }

  return (
    <header
      data-ready={ready ? "true" : "false"}
      className="site-header bg-[var(--glass)] backdrop-blur-2xl backdrop-saturate-150"
    >
      <div className="header-inner page-frame flex items-center gap-2 py-3 lg:gap-4">
        <Link href="/" prefetch className="nav-link shrink-0">
          <Wordmark />
        </Link>

        <nav
          aria-label="Main navigation"
          className="hidden items-center gap-0.5 text-sm lg:flex"
        >
          {HEADER_NAV.map((item) => (
            <NavLink
              key={item.href}
              href={item.href}
              active={navActive(pathname, item.href)}
            >
              <item.icon className="size-4 shrink-0" aria-hidden="true" />
              {item.label}
            </NavLink>
          ))}
          <ActivityToggle className="inline-flex min-h-11 items-center gap-2 rounded-[var(--radius-control)] px-3 py-2 text-sm text-muted hover:text-foreground" />
        </nav>
        <GlobalSearch className="relative hidden min-w-0 flex-1 lg:block lg:max-w-md" />
        <div className="header-actions ml-auto flex items-center gap-1 lg:gap-2">
          <IconButton
            ref={searchRef}
            label="Search"
            aria-expanded={searchOpen}
            aria-haspopup="dialog"
            className="header-control lg:hidden"
            onClick={() => setSearchOpen(true)}
          >
            <Search className="size-[18px]" aria-hidden="true" />
          </IconButton>
          <CartLink />
          <WalletButton compact />
          <IconButton
            ref={menuRef}
            type="button"
            className="header-control"
            aria-expanded={open}
            label="Menu"
            aria-haspopup="dialog"
            onClick={() => setOpen((value) => !value)}
          >
            <Menu className="size-[18px]" aria-hidden="true" />
          </IconButton>
        </div>
      </div>
      <Drawer
        open={open}
        onClose={() => setOpen(false)}
        title="Menu"
        testId="site-menu"
        returnFocusRef={menuRef}
      >
        <div className="flex flex-col gap-4">
          <section aria-labelledby="appearance-heading" className="space-y-3 border-b border-border pb-4">
            <h2 id="appearance-heading" className="flex items-center gap-2 text-xs font-semibold uppercase tracking-widest text-muted">
              <SlidersHorizontal className="size-3.5" aria-hidden="true" />
              Appearance
            </h2>
            <ThemeToggle />
            <div className="flex items-center gap-2">
              <AppearanceSwitch />
              <InfoTooltip label="About ambience">
                Cryptic fragments shift and ripple with your pointer. Reduced-motion preferences always take priority.
              </InfoTooltip>
            </div>
          </section>
          <nav aria-label="Menu navigation" className="flex flex-col gap-1">
            {MENU_NAV_BEFORE_ACTIVITY.map((item) => (
              <NavDrawerLink
                key={item.href}
                href={item.href}
                active={navActive(pathname, item.href)}
                onClick={() => setOpen(false)}
              >
                <item.icon className="size-4 shrink-0" aria-hidden="true" />
                {item.label}
              </NavDrawerLink>
            ))}
            <ActivityToggle
              returnFocusRef={menuRef}
              className="inline-flex min-h-11 items-center gap-2 rounded-[var(--radius-control)] px-3 py-2 text-left text-sm text-muted hover:bg-card hover:text-foreground"
              onClick={() => setOpen(false)}
            />
            {MENU_NAV_AFTER_ACTIVITY.map(item => <NavDrawerLink key={item.href}
              href={item.href}
              active={navActive(pathname, item.href)}
              onClick={() => setOpen(false)}
            >
              <item.icon className="size-4 shrink-0" aria-hidden="true" />
              {item.label}
            </NavDrawerLink>)}
          </nav>
          <section aria-labelledby="about-heading" data-testid="menu-about" className="space-y-3 border-t border-border pt-4">
            <h2 id="about-heading" className="flex items-center gap-2 text-xs font-semibold uppercase tracking-widest text-muted">
              <Info className="size-3.5" aria-hidden="true" />
              About
            </h2>
            <nav aria-label="About links" className="flex flex-col gap-1">
              <NavDrawerExternalLink href={SOCIAL_X.href} label={SOCIAL_X.label} title={SOCIAL_X.title}>
                Aggro on X
              </NavDrawerExternalLink>
              {ABOUT_LINKS.map((item) => (
                <NavDrawerLink key={item.href} href={item.href} active={navActive(pathname, item.href)} onClick={() => setOpen(false)}>
                  {item.label}
                </NavDrawerLink>
              ))}
            </nav>
            <div className="flex flex-wrap items-center gap-x-6 gap-y-2 px-3 text-xs text-muted">
              <ChainCoverage />
            </div>
          </section>
        </div>
      </Drawer>
      <Drawer
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        title="Search Aggro"
        testId="site-search"
        returnFocusRef={searchRef}
      >
        <GlobalSearch
          className="relative w-full"
          autoFocus
          onNavigate={() => setSearchOpen(false)}
        />
      </Drawer>
    </header>
  );
}
