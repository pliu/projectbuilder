import { Link, Route, Routes } from "react-router";
import { Layout } from "./components/Layout";
import { NewProject } from "./pages/NewProject";
import { ProjectList } from "./pages/ProjectList";
import { ProjectPage } from "./pages/ProjectPage";

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<ProjectList />} />
        <Route path="projects/new" element={<NewProject />} />
        <Route path="projects/:id" element={<ProjectPage />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}

function NotFound() {
  return (
    <section className="empty">
      <h1>There is nothing at this address</h1>
      <Link to="/">All projects</Link>
    </section>
  );
}
