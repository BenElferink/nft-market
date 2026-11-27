import { Badge } from "@/components/badge";
import { ChainMark, XGlyph } from "@/components/brand-marks";
import { IconLink } from "@/components/ui/button";
import { CHAIN_COVERAGE, SOCIAL_X } from "@/lib/nav";

/** The X link, shared by the footer and the menu's About block. */
export function XLink({ variant = "icon" }: { variant?: "icon" | "menu" }) {
  if (variant === "menu") {
    return (
      <a href={SOCIAL_X.href} aria-label={SOCIAL_X.label} title={SOCIAL_X.title} target="_blank" rel="noopener noreferrer" className="nav-link nav-tab inline-flex min-h-11 items-center gap-2 rounded-[var(--radius-control)] px-3 py-2 text-sm text-muted hover:text-foreground">
        <XGlyph className="size-4 shrink-0" />
        <span>Aggro on X</span>
      </a>
    );
  }
  return (
    <IconLink href={SOCIAL_X.href} label={SOCIAL_X.label} title={SOCIAL_X.title} target="_blank" rel="noopener noreferrer">
      <XGlyph className="size-4" />
    </IconLink>
  );
}

/** One span per chain; renders as siblings so each surface owns its container. */
export function ChainCoverage() {
  return (
    <>
      {CHAIN_COVERAGE.map((item) => (
        <span key={item.chain} className="inline-flex items-center gap-2">
          <ChainMark chain={item.chain} className="size-4" />
          {item.label}
          {item.soon ? <> <Badge size="s">Coming soon</Badge></> : null}
        </span>
      ))}
    </>
  );
}
