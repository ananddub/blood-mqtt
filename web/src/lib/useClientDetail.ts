import { useCallback, useEffect, useState } from 'react'
import { api, ApiError, type ClientDetail } from './api'

const POLL_MS = 2000

type State = { client?: ClientDetail; missing?: boolean; error?: string }

/** One client, read every two seconds until the page is left. */
export function useClientDetail(id: string, token: string) {
  const [state, setState] = useState<State>({})
  const [round, setRound] = useState(0)

  useEffect(() => {
    if (!token) return setState({})
    let timer: number
    let stopped = false
    const load = async () => {
      try {
        const client = await api.client(id)
        if (stopped) return
        setState({ client })
      } catch (e) {
        if (stopped) return
        const status = e instanceof ApiError ? e.status : 0
        const error = e instanceof ApiError ? e.message : 'Cannot reach the broker API'
        // Keep polling after a 404: the client may connect again.
        if (status === 404) setState({ missing: true })
        else setState((old) => ({ client: status === 401 || status === 403 ? undefined : old.client, error }))
      }
      timer = window.setTimeout(load, POLL_MS)
    }
    load()
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [id, token, round])

  return { ...state, refresh: useCallback(() => setRound((n) => n + 1), []) }
}
