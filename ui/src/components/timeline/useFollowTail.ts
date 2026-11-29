import { useCallback, useLayoutEffect, useRef, useState } from 'react'

const bottomThreshold = 24

export function useFollowTail() {
  const scroll = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const pinned = useRef(true)
  const [following, setFollowing] = useState(true)

  function onScroll() {
    const node = scroll.current
    if (!node) return
    pinned.current = node.scrollHeight - node.scrollTop - node.clientHeight <= bottomThreshold
    setFollowing(pinned.current)
  }

  const jump = useCallback(() => {
    const node = scroll.current
    if (!node) return
    pinned.current = true
    setFollowing(true)
    node.scrollTop = node.scrollHeight
  }, [])

  const reveal = useCallback((target: HTMLElement) => {
    target.focus({ preventScroll: true })
    target.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    onScroll()
  }, [])

  useLayoutEffect(() => {
    const viewport = scroll.current
    const body = content.current
    if (!viewport || !body) return
    jump()
    const observer = new ResizeObserver(() => {
      if (pinned.current) jump()
      else onScroll()
    })
    observer.observe(viewport)
    observer.observe(body)
    return () => observer.disconnect()
  }, [jump])

  return { scroll, content, onScroll, following, jump, reveal }
}
