import Link from "next/link";
import type { ReactNode } from "react";
import { LEGAL, LEGAL_LINKS, isPlaceholder } from "@/lib/legal";
import { PageIntro } from "@/components/page-intro";
import { PageShell } from "@/components/page-shell";

/** A fact the operator has not supplied yet; impossible to miss in review. */
export function Fill({ value }: { value: string }) {
  if (!isPlaceholder(value)) return <>{value}</>;
  return <mark data-placeholder className="rounded bg-accent/20 px-1 font-medium text-foreground">{value}</mark>;
}

export type LegalSection = { id: string; title: string; body: ReactNode };

/** Shared layout for the privacy policy and the terms: summary, contents, sections. */
export function LegalPage({
  title,
  summary,
  sections,
  testId,
}: {
  title: string;
  summary: ReactNode;
  sections: readonly LegalSection[];
  testId: string;
}) {
  const other = LEGAL_LINKS.find(link => link.label !== title);
  return (
    <PageShell width="reading" data-testid={testId}>
      <PageIntro title={title}>
        <p>
          Last updated {LEGAL.lastUpdated} · Effective <Fill value={LEGAL.effectiveDate} />
          {other ? <> · See also the <Link className="underline underline-offset-2 hover:text-foreground" href={other.href}>{other.label.toLowerCase()}</Link></> : null}
        </p>
      </PageIntro>
      <aside aria-label="Summary" className="rounded-[var(--radius-card)] border border-border bg-card p-4 text-sm leading-relaxed sm:p-5">
        <h2 className="mb-2 text-xs font-semibold uppercase tracking-widest text-muted">In short</h2>
        <div className="space-y-2">{summary}</div>
        <p className="mt-3 text-xs text-muted">
          This is a plain-language summary. The full text below is what applies.
        </p>
      </aside>
      <nav aria-label={`${title} contents`} className="text-sm">
        <h2 className="mb-2 text-xs font-semibold uppercase tracking-widest text-muted">Contents</h2>
        <ol className="grid gap-x-6 sm:grid-cols-2">
          {sections.map((section, index) => (
            <li key={section.id}>
              <a href={`#${section.id}`} className="inline-flex min-h-11 items-center gap-2 text-muted hover:text-foreground">
                <span className="w-5 tabular-nums">{index + 1}.</span>
                {section.title}
              </a>
            </li>
          ))}
        </ol>
      </nav>
      <div className="space-y-8">
        {sections.map((section, index) => (
          <section key={section.id} id={section.id} aria-labelledby={`${section.id}-heading`} className="scroll-mt-24 space-y-3">
            <h2 id={`${section.id}-heading`} className="text-lg font-semibold tracking-tight">
              {index + 1}. {section.title}
            </h2>
            <div className="legal-body space-y-3 text-sm leading-relaxed [&_a]:underline [&_a]:underline-offset-2 [&_li]:ml-5 [&_li]:list-disc [&_li]:pl-1 [&_ul]:space-y-1.5 [&_strong]:font-semibold">
              {section.body}
            </div>
          </section>
        ))}
      </div>
    </PageShell>
  );
}
