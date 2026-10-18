import type { ReactNode } from "react";

export function PageIntro({
  title,
  badge,
  children,
}: {
  title: string;
  badge?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="max-w-3xl space-y-2">
      <div className="mt-1 flex flex-wrap items-center gap-2">
        <h1 className="break-words text-xl font-semibold tracking-tight sm:text-2xl">{title}</h1>
        {badge}
      </div>
      {children ? <div className="mt-2 max-w-xl text-sm leading-relaxed text-muted">{children}</div> : null}
    </div>
  );
}
