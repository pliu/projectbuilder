import { Link, Outlet, useMatch } from "react-router";
import { useLiveUpdates } from "../live";

export function Layout() {
  const lost = useLiveUpdates();
  const home = useMatch("/");
  return (
    <>
      <header className="topbar">
        <div className="topbar-inner">
          <Link to="/" className="brand">
            <svg width="26" height="26" viewBox="0 0 26 26" aria-hidden="true" fill="none">
              <path d="m13 2 11 6-11 6L2 8z" fill="currentColor" />
              <path d="m2 13 11 6 11-6M2 18l11 6 11-6" stroke="currentColor" strokeWidth="2.4" strokeLinejoin="round" />
            </svg>
            projectbuilder
          </Link>
          {!home && <Link className="all-projects" to="/">All projects</Link>}
        </div>
      </header>
      <div role="status">
        {lost && <p className="connection">Connection lost. What you see may be out of date. Reconnecting…</p>}
      </div>
      <main>
        <Outlet />
      </main>
    </>
  );
}
