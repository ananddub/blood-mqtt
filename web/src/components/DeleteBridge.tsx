import { api } from '@/lib/api'
import { DeleteSheet } from './DeleteSheet'

/** Confirms and deletes the bridge called `name`; closed while `name` is undefined. */
export function DeleteBridge(props: { name?: string; onClose: () => void; onDeleted: () => unknown }) {
  return <DeleteSheet {...props} kind="connector" note="It stops forwarding at once." remove={api.remove} />
}
