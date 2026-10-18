import type { ReactNode } from "react";

export function PageIntro({
  kicker,
  title,
  badge,
  children,
}: {
  kicker?: string;
  title: string;
  badge?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="max-w-3xl space-y-2">
      {kicker ? (
        <p className="inline-flex rounded-full border border-accent/15 bg-accent/10 px-2.5 py-1 text-[11px] font-semibold uppercase tracking-[0.12em] text-accent">
          {kicker}
        </p>
      ) : null}
      <div className="mt-1 flex flex-wrap items-center gap-2">
        <h1 className="break-words text-3xl font-semibold tracking-tight sm:text-4xl">{title}</h1>
        {badge}
      </div>
      {children ? <div className="mt-2 max-w-xl text-sm leading-relaxed text-muted">{children}</div> : null}
    </div>
  );
}
