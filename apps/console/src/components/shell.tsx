"use client";

import type { ReactNode, Ref } from "react";
import { ConsoleLink } from "@/components/console-link";
import { consoleHref, routeTitle, type ConsoleRoute } from "@/lib/routes";

function indexersCurrent(route: ConsoleRoute): boolean {
  return route.name === "indexers" || route.name === "policy" || route.name === "market";
}

export function Shell({
  route,
  headingRef,
  signingOut,
  signOutError,
  onSignOut,
  children,
}: {
  route: ConsoleRoute;
  headingRef: Ref<HTMLHeadingElement>;
  signingOut: boolean;
  signOutError: string | null;
  onSignOut: () => void;
  children: ReactNode;
}) {
  const longTitle = route.name === "policy" || route.name === "market";
  const clusterHref = route.name === "cluster" ? consoleHref("/", { range: route.range }) : "/";
  const errorsHref = route.name === "errors" ? consoleHref("/errors", { pipeline: route.pipeline, state: route.state }) : "/errors/";
  const title = routeTitle(route);

  return (
    <>
      <a className="skip" href="#console-main">
        Skip to content
      </a>
      <header className="topbar">
        <p className="brand">
          <span>AGGRO</span>
          <strong>Owner console</strong>
          <span>Read only</span>
        </p>
        <nav className="nav" aria-label="Console">
          <ConsoleLink href={clusterHref} current={route.name === "cluster"}>
            Cluster
          </ConsoleLink>
          <ConsoleLink href="/indexers/" current={indexersCurrent(route)}>
            Indexers
          </ConsoleLink>
          <ConsoleLink href={errorsHref} current={route.name === "errors"}>
            Errors
          </ConsoleLink>
        </nav>
        <button type="button" onClick={onSignOut} disabled={signingOut}>
          {signingOut ? "Signing out…" : "Sign out"}
        </button>
      </header>
      <main id="console-main" tabIndex={-1}>
        <h1 ref={headingRef} tabIndex={-1} className={longTitle ? "break-all mono" : undefined}>
          {title}
        </h1>
        {signOutError ? (
          <p role="alert" className="banner danger">
            {signOutError}
          </p>
        ) : null}
        {children}
      </main>
    </>
  );
}
