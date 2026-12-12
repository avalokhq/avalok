import { useCallback, useState } from 'react'
import { api, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { plural } from '../../lib/format'
import type { Connection } from '../../lib/types'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { usedBySummary } from './fleetData'

/**
 * Delete a connection with confirm. When the server answers 409 in_use, explain what still uses it
 * and offer to delete it together with its sources (?cascade=true).
 */
export function useConnectionDelete() {
  const confirm = useConfirm()
  const toast = useToast()
  const [busyId, setBusyId] = useState<string | null>(null)

  const remove = useCallback(async (c: Connection) => {
    const ok = await confirm({
      title: `Delete ${c.name}?`,
      description: 'Avalok stops reading logs through this connection and forgets its stored credentials. Your logs at the source are not touched.',
      confirmLabel: 'Delete',
      danger: true,
    })
    if (!ok) return
    setBusyId(c.id)
    try {
      await api.deleteConnection(c.id)
      toast.success('Connection deleted', c.name)
      invalidate('connections')
    } catch (err) {
      const used = usedBySummary(err)
      if (!used) {
        toast.error("Couldn't delete the connection", errorMessage(err))
        return
      }
      const cascade = await confirm({
        title: `${c.name} is still in use`,
        description: `This connection still provides ${used.text}. Deleting it also deletes those sources, so people lose access to their logs in Avalok. Services are kept.`,
        confirmLabel: used.sources ? `Delete with ${plural(used.sources, 'source')}` : 'Delete with its sources',
        danger: true,
      })
      if (!cascade) return
      try {
        await api.deleteConnection(c.id, true)
        toast.success('Connection and sources deleted', c.name)
        invalidate('connections', 'sources', 'services')
      } catch (err2) {
        toast.error("Couldn't delete the connection", errorMessage(err2))
      }
    } finally {
      setBusyId(null)
    }
  }, [confirm, toast])

  return { busyId, remove }
}
