import { Badge } from "@/components/badge";
import { ChainMark, XGlyph } from "@/components/brand-marks";
import { IconLink } from "@/components/ui/button";
import { CHAIN_COVERAGE, SOCIAL_X } from "@/lib/nav";

/** The X icon link in the footer; the menu lists X as a regular row (NavDrawerExternalLink). */
export function XLink() {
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
