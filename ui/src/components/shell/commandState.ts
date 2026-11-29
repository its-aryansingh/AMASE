import { createContext, useContext } from 'react'

export const CommandsDisabledContext = createContext<string | undefined>(undefined)

export function useCommandsDisabledReason(): string | undefined {
  return useContext(CommandsDisabledContext)
}
