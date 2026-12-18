import path from "node:path";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const emptyModule = path.resolve(__dirname, "src/lib/empty-module.js");

const devApiTarget = process.env.ZAKURA_API_URL || "http://localhost:8787";
const hasExplicitPublicApi =
  Boolean(process.env.VITE_API_BASE_URL?.trim()) ||
  Boolean(process.env.NEXT_PUBLIC_API_BASE_URL?.trim());

export default defineConfig({
  plugins: [react()],
  envPrefix: ["VITE_", "NEXT_PUBLIC_"],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "src"),
      "next/navigation": path.resolve(__dirname, "src/spa/navigation.tsx"),
      "next/link": path.resolve(__dirname, "src/spa/link.tsx"),
      "next/dynamic": path.resolve(__dirname, "src/spa/dynamic.tsx"),
      "@terrastruct/d2": emptyModule,
      "@antv/infographic": emptyModule,
      mermaid: emptyModule,
      "stream-monaco": emptyModule,
    },
  },
  server: {
    port: Number(process.env.PORT || 3001),
    host: process.env.HOSTNAME || "0.0.0.0",
    proxy: hasExplicitPublicApi
      ? undefined
      : {
          "/api": {
            target: devApiTarget,
            changeOrigin: true,
            ws: true,
          },
        },
  },
  preview: {
    port: Number(process.env.PORT || 3001),
    host: process.env.HOSTNAME || "0.0.0.0",
  },
  optimizeDeps: {
    esbuildOptions: {
      target: "es2022",
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
  },
});
