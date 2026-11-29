import { parseWireEvent } from './events.ts'
import { positive, record, shape, string, unsigned } from './guards.ts'
import type { Connection } from '../state/model.ts'
import type { AmaseEvent } from './types.ts'

export type FeedUpdate =
  | { kind: 'event'; event: AmaseEvent }
  | { kind: 'connection'; connection: Connection }

export interface Feed {
  subscribe(publish: (update: FeedUpdate) => void, fromSeq?: number): () => void
}

export interface EventSourceLike {
  onerror: ((event: Event) => unknown) | null
  addEventListener(type: string, listener: (event: MessageEvent<unknown>) => void): void
  close(): void
}

export type EventSourceCtor = new (url: string) => EventSourceLike

export interface LiveFeedDeps {
  EventSource: EventSourceCtor
  setTimeout: (fn: () => void, ms: number) => ReturnType<typeof setTimeout>
  clearTimeout: (id: ReturnType<typeof setTimeout> | undefined) => void
  random: () => number
  now: () => number
}

const maxAttempts = 6
const hello = shape<{ last_seq: number; version: string }>({ last_seq: unsigned, version: string })

function extractUnknownSeq(json: string): number | undefined {
  try {
    const value: unknown = JSON.parse(json)
    return record(value) && positive(value.seq) ? value.seq : undefined
  } catch {
    return undefined
  }
}

export function createLiveFeed(deps: LiveFeedDeps): Feed {
  return {
    subscribe(publish, fromSeq = 0) {
      let cursor = fromSeq
      let target: number | undefined
      let source: EventSourceLike | undefined
      let retry: ReturnType<typeof setTimeout> | undefined
      let attempts = 0
      let stopped = false
      let online = false

      function progress() {
        if (target === undefined || online) return
        const received = Math.min(cursor, target)
        online = received === target
        publish({
          kind: 'connection',
          connection: online
            ? { status: 'online' }
            : { status: 'replaying', received, target },
        })
      }

      function connect() {
        if (stopped) return
        retry = undefined
        target = undefined
        online = false
        publish({ kind: 'connection', connection: { status: 'connecting' } })
        // EventSource owns the Last-Event-ID header. A replacement source
        // carries the same cursor in the server's explicit resume parameter.
        const current = new deps.EventSource('/api/events?from=' + cursor)
        source = current

        current.addEventListener('hello', (message: MessageEvent<unknown>) => {
          if (current !== source || typeof message.data !== 'string') return
          try {
            const greeting: unknown = JSON.parse(message.data)
            if (!hello(greeting)) return
            if (greeting.last_seq < cursor) {
              stopped = true
              source = undefined
              current.close()
              deps.clearTimeout(retry)
              retry = undefined
              publish({
                kind: 'connection',
                connection: {
                  status: 'failed',
                  message: 'The daemon journal was reset. Reload the page to resync.',
                  reload: true,
                },
              })
              return
            }
            attempts = 0
            target = greeting.last_seq
            progress()
          } catch {
            // Ignore malformed greetings while continuing to consume events.
          }
        })
        current.addEventListener('amase', (message: MessageEvent<unknown>) => {
          if (current !== source || typeof message.data !== 'string') return
          const event = parseWireEvent(message.data)
          if (event && event.seq > cursor) publish({ kind: 'event', event })
          // Even unknown event types advance the transport's replay cursor.
          const id = /^\d+$/.test(message.lastEventId) ? Number(message.lastEventId) : undefined
          if (unsigned(id)) cursor = Math.max(id, cursor)
          if (event) {
            cursor = Math.max(event.seq, cursor)
          } else {
            const seq = extractUnknownSeq(message.data)
            if (seq !== undefined) cursor = Math.max(seq, cursor)
          }
          progress()
        })
        current.onerror = () => {
          if (current !== source) return
          current.close()
          source = undefined
          const attempt = attempts++
          if (attempts >= maxAttempts) {
            publish({
              kind: 'connection',
              connection: {
                status: 'failed',
                message: 'Could not reconnect to the event stream.',
              },
            })
            return
          }
          const ceiling = Math.min(8000, 500 * 2 ** attempt)
          const delay = Math.max(500, Math.round(ceiling * (0.75 + deps.random() * 0.25)))
          publish({
            kind: 'connection',
            connection: {
              status: 'retrying',
              retryAt: deps.now() + delay,
              message: 'The event stream disconnected.',
            },
          })
          retry = deps.setTimeout(connect, delay)
        }
      }

      connect()
      return () => {
        stopped = true
        source?.close()
        source = undefined
        deps.clearTimeout(retry)
        retry = undefined
      }
    },
  }
}

const browserDefaults = (): LiveFeedDeps => ({
  EventSource: globalThis.EventSource,
  setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeout: (id) => globalThis.clearTimeout(id),
  random: Math.random,
  now: Date.now,
})

export const LiveFeed: Feed = {
  subscribe: (publish, fromSeq) => createLiveFeed(browserDefaults()).subscribe(publish, fromSeq),
}
