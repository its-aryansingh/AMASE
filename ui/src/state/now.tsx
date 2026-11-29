import { createContext, useContext, useEffect, useState } from 'react'

export const NowContext = createContext(Date.now)

export function useNow(interval = 1000) {
  const now = useContext(NowContext)
  const [sample, setSample] = useState(now)
  useEffect(() => {
    const update = () => setSample(now())
    update()
    const timer = setInterval(update, interval)
    return () => clearInterval(timer)
  }, [now, interval])
  return sample
}
