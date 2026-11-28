import { parseWireEvent } from '../events.ts'
import type { AmaseEvent, EventEnvelope } from '../types.ts'

const genesis = '0'.repeat(64)

export async function digest(text: string): Promise<string> {
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))
  return Array.from(new Uint8Array(bytes), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

export function isoTime(ms: number): string {
  return new Date(ms).toISOString().replace(/(\.\d*?[1-9])0+Z$|\.000Z$/, '$1Z')
}

interface RecordBody {
  seq: number
  ts: string
  kind: string
  session?: string
  actor: string
  body: object
  prev: string
}

interface JournalRecord extends RecordBody { hash: string }

export function encodeGoJSON(record: object): string {
  return JSON.stringify(record).replace(/[<>&\u2028\u2029]/g, (char) =>
    '\\u' + char.charCodeAt(0).toString(16).padStart(4, '0'))
}

export class ScenarioJournal {
  private records: JournalRecord[] = []

  async append(ts: string, kind: string, body: object, session?: string): Promise<JournalRecord> {
    const payload: RecordBody = {
      seq: this.records.length + 1, ts, kind, session, actor: 'amase', body,
      prev: this.records.at(-1)?.hash ?? genesis,
    }
    const record = { ...payload, hash: await digest(encodeGoJSON(payload)) }
    this.records.push(record)
    return record
  }

  async verify() {
    let tip = genesis
    let count = 0
    for (const { hash, ...payload } of this.records) {
      if (payload.seq !== count + 1 || payload.prev !== tip || hash !== await digest(encodeGoJSON(payload))) {
        return { ok: false, records: count, tip, error: 'The scenario chain failed verification.' }
      }
      count++
      tip = hash
    }
    return { ok: true, records: count, tip }
  }

  async appendEvent(time: number, envelope: EventEnvelope): Promise<AmaseEvent> {
    const { type, repo, task, session, turn, data } = envelope
    const body = { type, repo, task, session, turn, data }
    const { seq, ts, hash } = await this.append(isoTime(time), type, body, session)
    const event = parseWireEvent(JSON.stringify({ seq, ts, hash, ...body }))
    if (!event) throw new Error('Invalid scenario event ' + type)
    return event
  }
}
