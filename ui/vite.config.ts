import { writeFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'
import type { Plugin, ProxyOptions } from 'vite'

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

function buildApiProxy(rawUrl: string | undefined, rawToken: string | undefined): Record<string, ProxyOptions> | undefined {
  if (!rawUrl || !rawToken) return undefined
  const target = new URL(rawUrl)
  return {
    '/api': {
      target: target.origin,
      changeOrigin: true,
      ws: false,
      configure(proxy) {
        proxy.on('proxyReq', (proxyReq, req) => {
          proxyReq.setHeader('host', target.host)
          if (req.headers.origin) proxyReq.setHeader('origin', target.origin)
          proxyReq.setHeader('authorization', `Bearer ${rawToken}`)
        })
        proxy.on('proxyRes', (proxyRes, _req, res) => {
          if (proxyRes.headers['content-type']?.includes('text/event-stream')) {
            res.setHeader('cache-control', 'no-store')
            res.setHeader('x-accel-buffering', 'no')
            res.flushHeaders()
          }
        })
      },
    },
  }
}

const proxy = buildApiProxy(process.env.AMASE_URL?.trim(), process.env.AMASE_TOKEN?.trim())

export default defineConfig({
  plugins: [react(), tailwindcss(), preserveEmbedDirectory()],
  server: proxy ? { proxy } : undefined,
  build: {
    outDir: '../amase/web/dist',
    emptyOutDir: true,
  },
})
