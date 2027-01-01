import { useLayoutEffect, useRef } from 'react'

/** Moves the `.sliding-pill` under whichever child has `data-active="true"`. Written to the DOM, so no re-render. */
export function useSlidingPill<T extends HTMLElement>(key: string) {
  const root = useRef<T>(null)
  const pill = useRef<HTMLSpanElement>(null)
  useLayoutEffect(() => {
    const box = root.current
    if (!box) return
    const place = () => {
      const active = box.querySelector<HTMLElement>('[data-active="true"]')
      const mark = pill.current
      if (!mark) return
      mark.style.opacity = active ? '1' : '0'
      if (!active) return
      mark.style.width = `${active.offsetWidth}px`
      mark.style.height = `${active.offsetHeight}px`
      mark.style.transform = `translate(${active.offsetLeft}px, ${active.offsetTop}px)`
    }
    place()
    // Transitions start only after the first placement, so the pill never flies in from the corner.
    const frame = requestAnimationFrame(() => pill.current?.setAttribute('data-ready', ''))
    const observer = new ResizeObserver(place)
    observer.observe(box)
    box.querySelectorAll('[data-active]').forEach((el) => observer.observe(el))
    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
    }
  }, [key])
  return { root, pill }
}
