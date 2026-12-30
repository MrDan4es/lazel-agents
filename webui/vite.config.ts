import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";

// The build output is embedded into the Go runtime package
// (runtime/webui/dist) and is committed so Bazel builds stay hermetic.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": path.resolve(import.meta.dirname, "./src") },
  },
  base: "/",
  build: {
    outDir: "../runtime/webui/dist",
    emptyOutDir: true,
  },
});
