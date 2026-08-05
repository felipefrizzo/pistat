import { useState } from "preact/hooks";

import { login } from "./api";

interface LoginProps {
  onSignedIn: () => void;
}

export function Login({ onSignedIn }: LoginProps) {
  const [token, setToken] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = (event: Event) => {
    event.preventDefault();
    setBusy(true);
    setError(null);

    login(token)
      .then(onSignedIn)
      .catch((cause: Error) => setError(cause.message))
      .finally(() => setBusy(false));
  };

  return (
    <form class="login" onSubmit={submit}>
      <h1>pistat</h1>
      <p class="muted">
        The access token is printed once at first start. Recover it from the
        service log with <code>journalctl -u pistat</code>.
      </p>

      <input
        type="password"
        value={token}
        placeholder="Access token"
        autocomplete="current-password"
        onInput={(event) => setToken((event.target as HTMLInputElement).value)}
      />

      <button type="submit" disabled={busy || token === ""}>
        {busy ? "Checking…" : "Sign in"}
      </button>

      {error && <p class="error">{error}</p>}
    </form>
  );
}
