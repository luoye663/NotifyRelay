import path from "node:path";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const apiTarget =
  process.env.NOTIFYRELAY_API_TARGET ?? "http://127.0.0.1:26548";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  build: {
    chunkSizeWarningLimit: 900,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("/src/i18n/") && id.endsWith(".json"))
            return "translations";
          if (
            id.includes("/node_modules/i18next/") ||
            id.includes("/node_modules/react-i18next/")
          )
            return "i18next";
        },
      },
    },
  },
  server: {
    proxy: {
      "/api": {
        target: apiTarget,
      },
    },
  },
});
