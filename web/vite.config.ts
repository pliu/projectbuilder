import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

const target = `http://127.0.0.1:${Number(process.env.PORT || "8090")}`;

export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    // The part of the server's policy that stops remote images in diagrams.
    headers: { "Content-Security-Policy": "img-src 'self' data:" },
    proxy: {
      "/api": {
        target,
        changeOrigin: true,
        // The server only accepts changes from its own origin. Requests from other
        // websites keep theirs, so they are refused in development too.
        configure: (proxy) =>
          proxy.on("proxyReq", (out, req) => {
            if (req.headers.origin === `http://${req.headers.host}`) out.setHeader("Origin", target);
          }),
      },
    },
  },
  test: { environment: "jsdom", setupFiles: "./src/test-setup.ts", include: ["src/**/*.test.{ts,tsx}"] },
});
