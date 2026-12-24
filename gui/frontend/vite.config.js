import { defineConfig } from 'vite'

// Keep the editor and its transitive dependencies in a stable chunk,
// separate from the application modules that change with every UI fix.
export default defineConfig({
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('/node_modules/')) return 'vendor'
        },
      },
    },
  },
})
