import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, tokenStore, type Bridge, type Health, type Stats } from './api'

const POLL_MS = 2000
const HISTORY = 90

export type Sample = { at: number; in: number; out: number; connections: number }

export function useBroker() {
  const [token, setTokenState] = useState(tokenStore.get)
  const [health, setHealth] = useState<Health>()
  const [stats, setStats] = useState<Stats>()
  const [bridges, setBridges] = useState<Bridge[]>()
  const [history, setHistory] = useState<Sample[]>([])
  const [error, setError] = useState('')
  const prev = useRef<{ at: number; stats: Stats }>(undefined)
  // Bumped whenever older in-flight responses must be ignored.
  const generation = useRef(0)

  const clear = () => {
    prev.current = undefined
    setStats(undefined)
    setBridges(undefined)
    setHistory([])
  }

  const refresh = useCallback(async () => {
    const mine = ++generation.current
    try {
      const h = await api.health()
      if (mine !== generation.current) return
      setHealth(h)
      if (!tokenStore.get()) return setError('')
      const [s, b] = await Promise.all([api.stats(), api.bridges()])
      if (mine !== generation.current) return
      const at = Date.now()
      const last = prev.current
      prev.current = { at, stats: s }
      // Counters restart with the broker, so a drop in uptime starts a new series.
      if (last && s.uptime_seconds >= last.stats.uptime_seconds) {
        const secs = (at - last.at) / 1000
        if (secs >= 0.5) {
          const sample = {
            at,
            connections: s.connections,
            in: Math.max(0, s.messages_in - last.stats.messages_in) / secs,
            out: Math.max(0, s.messages_out - last.stats.messages_out) / secs,
          }
          setHistory((old) => [...old, sample].slice(-HISTORY))
        } else prev.current = last
      } else if (last) setHistory([])
      setStats(s)
      setBridges(b)
      setError('')
    } catch (e) {
      if (mine !== generation.current) return
      if (e instanceof ApiError && (e.status === 401 || e.status === 403)) clear()
      else if (!(e instanceof ApiError)) setHealth(undefined)
      setError(e instanceof ApiError ? e.message : 'Cannot reach the broker API')
    }
  }, [])

  useEffect(() => {
    let timer: number
    let stopped = false
    const loop = async () => {
      await refresh()
      if (!stopped) timer = window.setTimeout(loop, POLL_MS)
    }
    loop()
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [refresh])

  const setToken = (t: string) => {
    tokenStore.set(t)
    setTokenState(t)
    generation.current++
    clear()
    setError('')
    refresh()
  }

  return { token, setToken, health, stats, bridges, history, error, refresh }
}

export type BrokerState = ReturnType<typeof useBroker>
