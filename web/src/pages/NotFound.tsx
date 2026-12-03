import { Link } from "react-router";

export function NotFound() {
  return (
    <section className="empty">
      <h1>There is nothing at this address</h1>
      <Link to="/">All projects</Link>
    </section>
  );
}
