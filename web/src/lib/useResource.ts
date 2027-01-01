import { useCallback, useEffect, useState } from 'react'

/** Loads `load()` when signed in, and again on `refresh`. Counters update every few seconds. */
export function useResource<T>(load: () => Promise<T>, token: string, poll = 0) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const refresh = useCallback(async () => {
    if (!token) return setData(undefined)
    try {
      setData(await load())
      setError('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }, [load, token])
  useEffect(() => {
    refresh()
    if (!poll) return
    const timer = setInterval(refresh, poll)
    return () => clearInterval(timer)
  }, [refresh, poll])
  return { data, error, refresh }
}
