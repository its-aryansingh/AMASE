import { writeFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'
import type { Plugin } from 'vite'

function preserveEmbedDirectory(): Plugin {
  let keepFile: string
  return {
    name: 'preserve-go-embed-directory',
    apply: 'build',
    configResolved(config) {
      keepFile = resolve(config.root, config.build.outDir, '.keep')
    },
    async closeBundle() {
      await writeFile(keepFile, '')
    },
  }
}

export default defineConfig({
  plugins: [react(), tailwindcss(), preserveEmbedDirectory()],
  build: {
    outDir: '../amase/web/dist',
    emptyOutDir: true,
  },
})
