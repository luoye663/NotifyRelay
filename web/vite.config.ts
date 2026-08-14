import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

const apiTarget = process.env.NOTIFYRELAY_API_TARGET ?? "http://127.0.0.1:8080";

// https://vite.dev/config/
export default defineConfig({
  plugins: [vue()],
  build: {
    chunkSizeWarningLimit: 600,
  },
  server: {
    proxy: {
      "/api": {
        target: apiTarget,
      },
    },
  },
});
