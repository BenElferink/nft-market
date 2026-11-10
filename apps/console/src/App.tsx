import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { useQuery } from "@tanstack/react-query";
import { NavLink, Navigate, Route, Routes, useLocation } from "react-router";
import {
  Database,
  ChevronDown,
  LockKeyhole,
  LogOut,
  PlugZap,
  ShieldCheck,
  TriangleAlert,
  Workflow,
} from "lucide-react";
import { APIError, get, onSessionExpired, queryClient, request } from "./api";
import { record, time } from "./format";
import { Notice } from "./components";
import { Brand } from "./Brand";
import { ThemeToggle } from "./Theme";
import { ViewStateProvider } from "./ViewState";
const Screen = lazy(() =>
  import("./screens").then((module) => ({ default: module.Screen })),
);

const screens = [
  {
    path: "/indexers",
    name: "indexers",
    title: "Pipeline",
    icon: Workflow,
  },
  {
    path: "/providers",
    name: "providers",
    title: "Providers",
    icon: PlugZap,
  },
  {
    path: "/failures",
    name: "failures",
    title: "Failures",
    icon: TriangleAlert,
  },
  {
    path: "/database",
    name: "database",
    title: "Database",
    icon: Database,
  },
] as const;
function Redirect({ to = "/indexers" }: { to?: string }) {
  return <Navigate to={to} replace />;
}
export function App() {
  const location = useLocation();
  const [expired, setExpired] = useState(false);
  const [showExpired, setShowExpired] = useState(false);
  const hadSession = useRef(false);
  useEffect(
    () =>
      onSessionExpired(() => {
        setExpired(true);
        setShowExpired(hadSession.current);
      }),
    [],
  );
  const session = useQuery({
    queryKey: ["session"],
    queryFn: ({ signal }) => get("/api/v1/session", signal),
    enabled: !expired,
    retry: false,
    refetchInterval: (query) =>
      record(query.state.data).authenticated === true ? 15_000 : false,
    refetchIntervalInBackground: false,
  });
  const sessionData = record(session.data);
  useEffect(() => {
    if (sessionData.authenticated === true) hadSession.current = true;
  }, [sessionData.authenticated]);
  useEffect(() => {
    if (
      sessionData.authenticated !== true ||
      typeof sessionData.expiresAt !== "string"
    )
      return;
    const delay = Date.parse(sessionData.expiresAt) - Date.now();
    if (!Number.isFinite(delay)) return;
    const timer = setTimeout(
      () => {
        void queryClient.cancelQueries();
        queryClient.clear();
        setExpired(true);
        setShowExpired(true);
      },
      Math.max(0, delay),
    );
    return () => clearTimeout(timer);
  }, [sessionData.authenticated, sessionData.expiresAt]);
  if (location.search || location.hash)
    return <Navigate to={location.pathname} replace />;
  if (!expired && session.isPending)
    return (
      <div className="auth-shell">
        <Brand />
        <Notice>Checking your private session…</Notice>
      </div>
    );
  if (
    !expired &&
    session.isError &&
    !(session.error instanceof APIError && session.error.status === 401)
  )
    return (
      <div className="auth-shell">
        <Brand />
        <Notice alert>{session.error.message}</Notice>
        <button onClick={() => void session.refetch()}>Check connection</button>
      </div>
    );
  if (expired || sessionData.authenticated !== true)
    return (
      <Login
        expired={showExpired}
        onSuccess={() => {
          setExpired(false);
          setShowExpired(false);
          void queryClient.invalidateQueries({ queryKey: ["session"] });
        }}
      />
    );
  return (
    <ViewStateProvider>
      <Shell
        expiresAt={sessionData.expiresAt}
        onSignOut={() => {
          hadSession.current = false;
          setShowExpired(false);
          setExpired(true);
        }}
      />
    </ViewStateProvider>
  );
}
function Login({
  expired,
  onSuccess,
}: {
  expired: boolean;
  onSuccess: () => void;
}) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [waitUntil, setWaitUntil] = useState(0);
  const [now, setNow] = useState(Date.now);
  const password = useRef<HTMLInputElement>(null);
  const remaining = Math.max(0, Math.ceil((waitUntil - now) / 1000));
  useEffect(() => {
    if (!waitUntil) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [waitUntil]);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || remaining) return;
    setPending(true);
    setError("");
    const value = password.current?.value ?? "";
    try {
      const result = await request<
        import("./api").ResponseFor<"/api/v1/session">
      >("/api/v1/session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: value }),
      });
      if (password.current) password.current.value = "";
      if (record(result).authenticated !== true)
        throw new Error("Sign in was not confirmed by the server.");
      queryClient.clear();
      onSuccess();
    } catch (caught) {
      if (password.current) {
        password.current.value = "";
        password.current.focus();
      }
      const failure = caught as Error;
      setError(
        failure instanceof APIError && failure.status === 401
          ? "The password was not accepted. Try again."
          : failure.message,
      );
      if (failure instanceof APIError && failure.retryAfter) {
        setNow(Date.now());
        setWaitUntil(Date.now() + failure.retryAfter * 1000);
      }
    } finally {
      setPending(false);
    }
  }
  return (
    <main className="auth-shell">
      <div className="auth-brand">
        <Brand />
        <ThemeToggle />
      </div>
      <div className="auth-card">
        <div className="auth-lock">
          <LockKeyhole size={24} aria-hidden="true" />
        </div>
        <p className="eyebrow">PRIVATE / OWNER ACCESS</p>
        <h1>See the whole picture.</h1>
        <p>
          Your pipelines, providers and the details that matter. One private
          workspace.
        </p>
        {expired ? (
          <Notice>Your session ended. Sign in to continue.</Notice>
        ) : null}
        <form onSubmit={submit}>
          <label htmlFor="owner-password">Owner password</label>
          <input
            id="owner-password"
            ref={password}
            type="password"
            autoComplete="current-password"
            required
            autoFocus
            maxLength={256}
            disabled={pending}
          />
          <button
            className="primary"
            type="submit"
            disabled={pending || remaining > 0}
          >
            {pending
              ? "Signing in…"
              : remaining
                ? `Try again in ${remaining}s`
                : "Enter control room"}
            <ShieldCheck size={15} aria-hidden="true" />
          </button>
          {error ? (
            <p role="alert" className="form-error">
              {error}
            </p>
          ) : null}
        </form>
        <div className="auth-foot">
          <LockKeyhole size={12} aria-hidden="true" /> Read only · Private
          session · 12 hours
        </div>
      </div>
      <p className="auth-note">Aggro owner observability</p>
    </main>
  );
}
function Shell({
  expiresAt,
  onSignOut,
}: {
  expiresAt: unknown;
  onSignOut: () => void;
}) {
  const [signOutError, setSignOutError] = useState("");
  const [signingOut, setSigningOut] = useState(false);
  const location = useLocation();
  const main = useRef<HTMLElement>(null);
  const tools = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    // A restored inspector owns focus when returning to its section.
    if (
      !(
        document.activeElement instanceof HTMLElement &&
        document.activeElement.closest("[data-inspector]")
      )
    )
      main.current?.focus({ preventScroll: true });
  }, [location.pathname]);
  async function signOut() {
    setSigningOut(true);
    setSignOutError("");
    try {
      await request("/api/v1/session", { method: "DELETE" });
      void queryClient.cancelQueries();
      queryClient.clear();
      onSignOut();
    } catch (error) {
      setSignOutError((error as Error).message);
    } finally {
      setSigningOut(false);
    }
  }
  return (
    <>
      <a
        className="skip-link"
        href="#main"
        onClick={(event) => {
          event.preventDefault();
          main.current?.focus();
        }}
      >
        Skip to content
      </a>
      <div className="app-shell">
        <div className="workspace">
          <header className="console-header">
            <NavLink
              className="brand-link"
              to="/indexers"
              aria-label="Aggro Pro control room"
            >
              <Brand />
            </NavLink>
            <nav aria-label="Console sections">
              {screens.slice(0, 2).map((screen) => (
                <SectionLink key={screen.path} screen={screen} />
              ))}
              <details
                className={`tools-navigation ${["/database", "/failures"].includes(location.pathname) ? "active" : ""}`}
                ref={tools}
                onBlur={(event) => {
                  if (!event.currentTarget.contains(event.relatedTarget))
                    event.currentTarget.open = false;
                }}
                onKeyDown={(event) => {
                  if (event.key === "Escape") {
                    event.currentTarget.open = false;
                    event.currentTarget.querySelector("summary")?.focus();
                  }
                }}
              >
                <summary>
                  Tools <ChevronDown size={13} aria-hidden="true" />
                </summary>
                <div className="tools-links">
                  {screens.slice(2).map((screen) => (
                    <SectionLink
                      key={screen.path}
                      screen={screen}
                      onNavigate={() => {
                        if (tools.current) tools.current.open = false;
                      }}
                    />
                  ))}
                </div>
              </details>
            </nav>
            <div className="console-actions">
              <ThemeToggle />
              <span
                className="private-session"
                title={`Expires ${time(expiresAt)}`}
              >
                <LockKeyhole size={14} aria-hidden="true" /> Read only
              </span>
              <button
                className="quiet"
                disabled={signingOut}
                aria-label="Sign out"
                onClick={() => void signOut()}
              >
                <LogOut size={15} aria-hidden="true" />
                <span>Sign out</span>
              </button>
            </div>
          </header>
          <main id="main" tabIndex={-1} ref={main}>
            {signOutError ? <Notice alert>{signOutError}</Notice> : null}
            <Suspense fallback={<Notice>Loading console section…</Notice>}>
              <Routes>
                <Route path="/" element={<Redirect />} />
                <Route path="/overview" element={<Redirect />} />
                <Route path="/infrastructure" element={<Redirect />} />
                <Route path="/sources" element={<Redirect to="/providers" />} />
                {screens.map((screen) => (
                  <Route
                    key={screen.path}
                    path={screen.path}
                    element={<Screen name={screen.name} />}
                  />
                ))}
                <Route
                  path="*"
                  element={
                    <div>
                      <h1>Page not found</h1>
                      <p>The requested console section does not exist.</p>
                      <NavLink to="/indexers">Open pipeline</NavLink>
                    </div>
                  }
                />
              </Routes>
            </Suspense>
          </main>
        </div>
      </div>
    </>
  );
}

function SectionLink({
  screen: { path, name, title, icon: Icon },
  onNavigate,
}: {
  screen: (typeof screens)[number];
  onNavigate?: () => void;
}) {
  const sectionId =
    name === "indexers"
      ? "pipeline"
      : name === "providers"
        ? "providers"
        : "diagnostics";
  return (
    <NavLink
      to={path}
      aria-label={title}
      onClick={(event) => {
        if (
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        )
          return;
        onNavigate?.();
        const section = document.getElementById(sectionId);
        section?.scrollIntoView?.({ block: "start" });
        section
          ?.querySelector<HTMLElement>("h2, h1")
          ?.focus({ preventScroll: true });
      }}
      className={({ isActive }) => (isActive ? "active" : "")}
    >
      <Icon size={16} aria-hidden="true" />
      <span>{title}</span>
    </NavLink>
  );
}
