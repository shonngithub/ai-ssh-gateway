import { defineConfig } from 'vite'

export default defineConfig({
  build: {
    outDir: '../cmd/desktop/web',
    emptyOutDir: true,
    rollupOptions: { external: ['wails-runtime'], output: { paths: { 'wails-runtime': '/wails/runtime.js' } } },
  },
})
