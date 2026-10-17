"use client";

import { useEffect, useRef, useState, type FormEvent } from "react";
import { createSession } from "@/lib/api";
import { loginMessage } from "@/lib/labels";

export function LoginForm({ onSuccess }: { onSuccess: () => void }) {
  const [password, setPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const submitted = password;
    if (!submitted) {
      setMessage("Enter the owner password.");
      return;
    }
    setPassword("");
    setPending(true);
    setMessage(null);
    const failure = await createSession(submitted);
    setPending(false);
    if (failure) {
      setMessage(loginMessage(failure));
      return;
    }
    onSuccess();
  }

  return (
    <form method="post" action="/api/session" onSubmit={onSubmit} aria-busy={pending}>
      <div className="field">
        <label htmlFor="console-password">Password</label>
        <input
          ref={inputRef}
          id="console-password"
          name="password"
          type="password"
          autoComplete="current-password"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          required
          value={password}
          aria-describedby={message ? "login-error" : undefined}
          onChange={(event) => setPassword(event.target.value)}
        />
      </div>
      {message ? (
        <p id="login-error" role="alert" className="banner danger">
          {message}
        </p>
      ) : null}
      <button className="primary" type="submit" disabled={pending}>
        {pending ? "Signing in…" : "Sign in"}
      </button>
    </form>
  );
}

export function LoginScreen({ onSuccess }: { onSuccess: () => void }) {
  return (
    <main id="console-main" tabIndex={-1} className="login-wrap">
      <a className="skip" href="#console-main">
        Skip to content
      </a>
      <div className="login-card">
        <p className="meta">AGGRO</p>
        <h1>Sign in</h1>
        <LoginForm onSuccess={onSuccess} />
      </div>
    </main>
  );
}
