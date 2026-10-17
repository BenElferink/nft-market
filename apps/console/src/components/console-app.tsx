"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ClusterRoute } from "@/components/cluster-view";
import { ErrorsRoute } from "@/components/errors-view";
import { IndexersRoute } from "@/components/indexers-view";
import { LoginScreen } from "@/components/login-form";
import { MarketRoute } from "@/components/market-view";
import { PolicyRoute } from "@/components/policy-view";
import { ConsoleLink } from "@/components/console-link";
import { Shell } from "@/components/shell";
import { UnauthorizedProvider } from "@/components/unauthorized";
import { useConsoleLocation } from "@/components/use-console-location";
import { deleteSession, readSession, type SessionState } from "@/lib/api";
import { navigate } from "@/lib/navigate";
import { parseRoute, routeTitle } from "@/lib/routes";

export function ConsoleApp() {
  const location = useConsoleLocation();
  const [session, setSession] = useState<SessionState | "checking">("checking");
  const [nonce, setNonce] = useState(0);
  const [signingOut, setSigningOut] = useState(false);
  const [signOutError, setSignOutError] = useState<string | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const skipHeadingFocus = useRef(true);

  useEffect(() => {
    let cancelled = false;
    void readSession().then((result) => {
      if (!cancelled) setSession(result);
    });
    return () => {
      cancelled = true;
    };
  }, [nonce]);

  const route = location ? parseRoute(location.pathname, location.search) : null;

  useEffect(() => {
    if (!location || session === "checking" || session === "unreachable") return;
    const current = parseRoute(location.pathname, location.search);
    if (session === "anonymous" && current.name !== "login") navigate("/login/", "replace");
    if (session === "authenticated" && current.name === "login") navigate("/", "replace");
  }, [location, session]);

  useEffect(() => {
    if (!location) return;
    document.title = `${routeTitle(parseRoute(location.pathname, location.search))} · Aggro console`;
  }, [location]);

  const pathname = location?.pathname ?? null;
  useEffect(() => {
    if (!pathname || session !== "authenticated") return;
    if (skipHeadingFocus.current) {
      skipHeadingFocus.current = false;
      return;
    }
    headingRef.current?.focus();
  }, [pathname, session]);

  const onUnauthorized = useCallback(() => {
    setSession("anonymous");
    navigate("/login/", "replace");
  }, []);

  async function signOut() {
    setSigningOut(true);
    setSignOutError(null);
    const result = await deleteSession();
    setSigningOut(false);
    if (result === "gone") {
      setSession("anonymous");
      navigate("/login/", "replace");
      return;
    }
    setSignOutError(result === "unreachable" ? "Could not reach the console to sign out." : "Sign out failed. The session is still active.");
  }

  if (!location || session === "checking" || !route) {
    return (
      <main id="console-main" tabIndex={-1}>
        <p role="status">Checking session…</p>
      </main>
    );
  }

  if (session === "unreachable") {
    return (
      <main id="console-main" tabIndex={-1} className="login-wrap">
        <h1>Console unavailable</h1>
        <p role="alert">The session check did not complete.</p>
        <button type="button" onClick={() => setNonce((current) => current + 1)}>
          Try again
        </button>
      </main>
    );
  }

  if (session === "anonymous" && route.name !== "login") {
    return (
      <main id="console-main" tabIndex={-1}>
        <p role="status">Redirecting to sign in…</p>
      </main>
    );
  }

  if (session === "anonymous" || route.name === "login") {
    if (session === "authenticated") {
      return (
        <main id="console-main" tabIndex={-1}>
          <p role="status">Opening the console…</p>
        </main>
      );
    }
    return (
      <LoginScreen
        onSuccess={() => {
          setSession("authenticated");
          setSignOutError(null);
          navigate("/", "replace");
        }}
      />
    );
  }

  let body = <p>This page is not part of the console.</p>;
  if (route.name === "cluster") body = <ClusterRoute range={route.range} />;
  if (route.name === "indexers") body = <IndexersRoute />;
  if (route.name === "policy") body = <PolicyRoute policy={route.policy} />;
  if (route.name === "market") body = <MarketRoute address={route.address} />;
  if (route.name === "errors") body = <ErrorsRoute pipeline={route.pipeline} state={route.state} />;

  return (
    <UnauthorizedProvider value={onUnauthorized}>
      <Shell route={route} headingRef={headingRef} signingOut={signingOut} signOutError={signOutError} onSignOut={() => void signOut()}>
        {route.name === "unknown" ? (
          <p>
            This page is not part of the console. <ConsoleLink href="/">Cluster overview</ConsoleLink>
          </p>
        ) : (
          body
        )}
      </Shell>
    </UnauthorizedProvider>
  );
}
