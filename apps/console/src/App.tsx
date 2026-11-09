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
  LayoutDashboard,
  Layers3,
  LockKeyhole,
  LogOut,
  PlugZap,
  ShieldCheck,
  TriangleAlert,
  Workflow,
} from "lucide-react";
import { APIError, get, onSessionExpired, queryClient, request } from "./api";
import { format, record, time } from "./format";
import { Notice } from "./components";
const Screen = lazy(() =>
  import("./screens").then((module) => ({ default: module.Screen })),
);

const screens = [
  {
    path: "/overview",
    name: "overview",
    title: "Overview",
    description: "Progress & attention",
    icon: LayoutDashboard,
    primary: true,
  },
  {
    path: "/indexers",
    name: "indexers",
    title: "Pipeline",
    description: "Chain → assets",
    icon: Workflow,
    primary: true,
  },
  {
    path: "/database",
    name: "database",
    title: "Database",
    description: "Queries & storage",
    icon: Database,
    primary: true,
  },
  {
    path: "/failures",
    name: "failures",
    title: "Failures",
    description: "Stuck work",
    icon: TriangleAlert,
    primary: true,
  },
  {
    path: "/infrastructure",
    name: "infrastructure",
    title: "Render",
    description: "Services & broker",
    icon: Layers3,
    primary: false,
  },
  {
    path: "/sources",
    name: "sources",
    title: "Sources",
    description: "Data freshness",
    icon: PlugZap,
    primary: false,
  },
] as const;
function LandingRedirect() {
  const location = useLocation();
  return (
    <Navigate
      to={{
        pathname: "/overview",
        search: location.search,
        hash: location.hash,
      }}
      replace
    />
  );
}
function OverviewRoute() {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  return params.has("stage") || params.has("node") ? (
    <Navigate
      to={{
        pathname: "/indexers",
        search: location.search,
        hash: location.hash,
      }}
      replace
    />
  ) : (
    <Screen name="overview" />
  );
}
function Brand() {
  return (
    <div className="brand">
      <span className="mark" aria-hidden="true">
        a<span>_</span>
      </span>
      <div>
        AGGRO<small>CONTROL ROOM</small>
      </div>
    </div>
  );
}
export function App() {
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
    <Shell
      expiresAt={sessionData.expiresAt}
      onSignOut={() => {
        hadSession.current = false;
        setShowExpired(false);
        setExpired(true);
      }}
    />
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
      <Brand />
      <div className="auth-card">
        <div className="auth-lock">
          <LockKeyhole size={24} aria-hidden="true" />
        </div>
        <p className="eyebrow">PRIVATE / OWNER ACCESS</p>
        <h1>Inside the system.</h1>
        <p>Read the evidence. Understand the work in motion.</p>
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
  useEffect(() => {
    main.current?.focus();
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
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <div className="app-shell">
        <aside className="sidebar">
          <Brand />
          <div className="environment">
            <span className="dot" /> Owner observability
            <small>Render · stored SQL evidence</small>
          </div>
          <nav aria-label="Console sections">
            {screens.map(
              ({ path, title, description, icon: Icon, primary }) => (
                <NavLink
                  to={path}
                  aria-label={title}
                  key={path}
                  className={({ isActive }) =>
                    `${isActive ? "active" : ""} ${primary ? "nav-primary" : "nav-secondary"}`
                  }
                >
                  <Icon size={16} aria-hidden="true" />
                  <span className="nav-copy">
                    <span>{title}</span>
                    <small className="nav-description">{description}</small>
                  </span>
                </NavLink>
              ),
            )}
          </nav>
          <div className="sidebar-foot">
            <LockKeyhole size={13} aria-hidden="true" /> Owner · read only
            <small>No operational write access</small>
          </div>
        </aside>
        <div className="workspace">
          <header className="topbar">
            <span className="mono">
              AGGRO <span className="dim">/ owner</span>
            </span>
            <div>
              <span
                className="private-session"
                title={`Expires ${time(expiresAt)}`}
              >
                <ShieldCheck size={13} aria-hidden="true" />
                Private session
              </span>
              <button
                className="quiet"
                disabled={signingOut}
                onClick={() => void signOut()}
              >
                <LogOut size={13} aria-hidden="true" />
                Sign out
              </button>
            </div>
          </header>
          <main id="main" tabIndex={-1} ref={main}>
            {signOutError ? <Notice alert>{signOutError}</Notice> : null}
            <Suspense fallback={<Notice>Loading console section…</Notice>}>
              <Routes>
                <Route path="/" element={<LandingRedirect />} />
                {screens.map((screen) => (
                  <Route
                    key={screen.path}
                    path={screen.path}
                    element={
                      screen.name === "overview" ? (
                        <OverviewRoute />
                      ) : (
                        <Screen name={screen.name} />
                      )
                    }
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
            <footer>
              <span>
                <LockKeyhole size={11} aria-hidden="true" /> Read only owner
                console
              </span>
              <span>
                Unknown data remains unknown · {format("SQL observations")}
              </span>
            </footer>
          </main>
        </div>
      </div>
    </>
  );
}
