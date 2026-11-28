import type { JsonValue } from './types.ts'

export type Guard<T> = (value: unknown) => value is T
type Fields<T> = { [Key in keyof T]-?: Guard<T[Key]> }

export function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export function shape<T>(fields: Fields<T>): Guard<T> {
  return (value): value is T => {
    if (!record(value)) return false
    return Object.keys(fields).every((key) => {
      const guard = fields[key as keyof T]
      return guard(Object.hasOwn(value, key) ? value[key] : undefined)
    })
  }
}

export const string: Guard<string> = (value) => typeof value === 'string'
export const boolean: Guard<boolean> = (value) => typeof value === 'boolean'
export const number: Guard<number> = (value): value is number => typeof value === 'number' && Number.isFinite(value)
export const int: Guard<number> = (value): value is number => number(value) && Number.isSafeInteger(value)
export const unsigned: Guard<number> = (value): value is number => int(value) && value >= 0
export const positive: Guard<number> = (value): value is number => unsigned(value) && value > 0
export const timestamp: Guard<string> = (value): value is string => string(value) &&
  /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$/.test(value) &&
  Number.isFinite(Date.parse(value))
export const sha256: Guard<string> = (value): value is string => string(value) && /^[0-9a-f]{64}$/i.test(value)

export function optional<T>(guard: Guard<T>): Guard<T | undefined> {
  return (value) => value === undefined || guard(value)
}

export function nullable<T>(guard: Guard<T>): Guard<T | null> {
  return (value) => value === null || guard(value)
}

export function array<T>(guard: Guard<T>): Guard<T[]> {
  return (value) => Array.isArray(value) && value.every(guard)
}

export function dictionary<T>(guard: Guard<T>): Guard<Record<string, T>> {
  return (value): value is Record<string, T> => record(value) && Object.values(value).every(guard)
}

export const strings = array(string)

// RawMessage fields reach this guard only after JSON.parse.
export const parsedJSON: Guard<JsonValue> = (value): value is JsonValue => value !== undefined
