export const chipTones = ['neutral', 'ok', 'deny', 'warn', 'info', 'signal', 'pin'] as const
export type ChipTone = typeof chipTones[number]
