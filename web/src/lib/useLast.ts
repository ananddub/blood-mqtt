import { useState } from 'react'

/** The last defined value, so a sheet keeps its content while it slides out. */
export function useLast<T>(value: T | undefined) {
  const [last, setLast] = useState(value)
  if (value !== undefined && value !== last) setLast(value)
  return value ?? last
}
