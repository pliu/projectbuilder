import { Route, Routes } from "react-router";
import { Layout } from "./components/Layout";
import { NewProject } from "./pages/NewProject";
import { NotFound } from "./pages/NotFound";
import { ProjectList } from "./pages/ProjectList";
import { ProjectPage } from "./pages/ProjectPage";

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<ProjectList />} />
        <Route path="projects/new" element={<NewProject />} />
        <Route path="projects/:id/*" element={<ProjectPage />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}
