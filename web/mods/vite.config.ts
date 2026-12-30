import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

export default defineConfig({
  // The program decides below which path it serves the page.
  base: "./",
  plugins: [vue()],
  server: {
    port: 5181,
    host: "127.0.0.1",
    strictPort: true,
    // For `mtpm ui --listen 127.0.0.1:33350 --no-browser`.
    proxy: {
      "/api": { target: "http://127.0.0.1:33350", changeOrigin: true },
      "/config.json": { target: "http://127.0.0.1:33350", changeOrigin: true },
    },
  },
  build: {
    // Committed and embedded by the Go package. CI compares it with the source.
    outDir: "../../modsui/dist",
    emptyOutDir: true,
    license: { fileName: "THIRD_PARTY.md" },
    rolldownOptions: {
      output: { entryFileNames: "app.js", assetFileNames: "app[extname]" },
    },
  },
});
