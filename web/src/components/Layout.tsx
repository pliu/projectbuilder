import { Link, Outlet } from "react-router";
import { useLiveUpdates } from "../live";

export function Layout() {
  const lost = useLiveUpdates();
  return (
    <>
      <header className="topbar">
        <Link to="/" className="brand">
          projectbuilder
        </Link>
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
