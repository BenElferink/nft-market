"use client";

import Link from "next/link";
import { useId, type ReactNode } from "react";
import { CopyButton } from "@/components/copy-button";

/**
 * A value that may be cut short: the full text shows on hover and keyboard focus,
 * with a copy icon beside it. `href` makes the value a link (`external` opens a new tab).
 */
export function FullValue({ value, display, copyLabel, href, external = false, className = "", testId, copyTestId, linkLabel, fill = false }: {
  value: string;
  display?: ReactNode;
  copyLabel: string;
  href?: string;
  external?: boolean;
  className?: string;
  testId?: string;
  copyTestId?: string;
  linkLabel?: string;
  /** Inside a cell: the copy button sits at the cell's right edge. Otherwise it follows the text. */
  fill?: boolean;
}) {
  const id = useId();
  const text = `min-w-0 truncate ${className}`;
  const shared = { "aria-describedby": id, "data-testid": testId, "data-value": value, onClick: (event: { stopPropagation: () => void }) => event.stopPropagation() };
  return (
    <span className={`flex min-w-0 items-center gap-1 ${fill ? "w-full justify-between" : ""}`}>
      <span className="group/value relative flex min-w-0">
        {!href ? <span {...shared} tabIndex={0} className={text}>{display ?? value}</span>
          : external ? <a {...shared} href={href} target="_blank" rel="noopener noreferrer" className={`${text} underline underline-offset-2`}>{display ?? value}</a>
            : <Link {...shared} href={href} aria-label={linkLabel} className={`${text} hover:text-foreground`}>{display ?? value}</Link>}
        <span id={id} role="tooltip" className="hidden absolute left-0 top-full z-20 w-max max-w-[min(16rem,calc(100vw-2rem))] break-all rounded-[var(--radius-control)] border border-border bg-surface p-2 text-xs font-medium normal-case text-foreground shadow-lg group-focus-within/value:block group-hover/value:block">{value}</span>
      </span>
      <CopyButton iconOnly value={value} ariaLabel={copyLabel} testId={copyTestId} />
    </span>
  );
}
