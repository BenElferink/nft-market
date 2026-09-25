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
    <div className="max-w-3xl">
      {kicker ? <p className="text-[11px] font-semibold uppercase tracking-[0.16em] text-accent">{kicker}</p> : null}
      <div className="mt-1 flex flex-wrap items-center gap-2">
        <h1 className="text-3xl font-semibold tracking-tight">{title}</h1>
        {badge}
      </div>
      {children ? <div className="mt-2 max-w-xl text-sm text-muted">{children}</div> : null}
    </div>
  );
}
