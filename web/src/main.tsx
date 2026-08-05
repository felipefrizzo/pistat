import { render } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";

import { isAuthenticated } from "./api";
import { Dashboard } from "./dashboard";
import { Login } from "./login";

import "../vendor/uplot/dist/uPlot.min.css";
import "./styles.css";

function App() {
  const [signedIn, setSignedIn] = useState<boolean | null>(null);

  useEffect(() => {
    isAuthenticated()
      .then(setSignedIn)
      .catch(() => setSignedIn(false));
  }, []);

  const onSignedIn = useCallback(() => setSignedIn(true), []);
  const onSignedOut = useCallback(() => setSignedIn(false), []);

  if (signedIn === null) {
    return <p class="muted">Connecting…</p>;
  }

  return signedIn ? (
    <Dashboard onSignedOut={onSignedOut} />
  ) : (
    <Login onSignedIn={onSignedIn} />
  );
}

const root = document.getElementById("root");
if (root) {
  render(<App />, root);
}
