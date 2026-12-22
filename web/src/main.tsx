import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router";
import { ApiError } from "./api/client";
import { App } from "./App";
import "./styles.css";
import "./project/workspace.css";
import "./project/turns.css";

const root = document.getElementById("root");
if (!root) throw new Error("missing #root element");

const client = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: Infinity, // live updates say when something has changed
      networkMode: "always", // the server is on this computer
      retry: (failures, error) => failures < 2 && !(error instanceof ApiError && error.status > 0 && error.status < 500),
    },
    mutations: { networkMode: "always" },
  },
});

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
