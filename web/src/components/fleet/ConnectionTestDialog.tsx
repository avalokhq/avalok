import { useEffect, useState } from 'react'
import { RotateCw } from 'lucide-react'
import { api } from '../../lib/api'
import type { Connection, TestStep } from '../../lib/types'
import { invalidate } from '../../lib/query'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Spinner from '../ui/Spinner'
import Alert from '../ui/Alert'
import TestSteps from '../forms/TestSteps'
import { ErrorAlert } from '../forms/QueryState'

/** Runs the saved connection's checks and shows the step-by-step result. */
export default function ConnectionTestDialog({ connection, onClose }: { connection: Connection; onClose: () => void }) {
  const [run, setRun] = useState(0)
  const [state, setState] = useState<{ run: number; steps?: TestStep[]; error?: unknown }>({ run: -1 })

  useEffect(() => {
    let cancelled = false
    api.testConnection(connection.id)
      .then(res => { if (!cancelled) setState({ run, steps: res.steps ?? [] }) })
      .catch(error => { if (!cancelled) setState({ run, error }) })
      .finally(() => { if (!cancelled) invalidate('connections') })
    return () => { cancelled = true }
  }, [connection.id, run])

  const pending = state.run !== run

  return (
    <Modal
      title={`Test ${connection.name}`}
      description="Avalok connects with the saved settings and checks each step it needs to read logs."
      size="md"
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" leftIcon={<RotateCw />} disabled={pending} onClick={() => setRun(r => r + 1)}>Run again</Button>
          <Button onClick={onClose}>Done</Button>
        </>
      }
    >
      <div aria-live="polite">
        {pending ? (
          <Spinner label="Testing the connection…" size="md" />
        ) : state.error != null ? (
          <ErrorAlert error={state.error} title="The test couldn't run" onRetry={() => setRun(r => r + 1)} />
        ) : state.steps && state.steps.length > 0 ? (
          <TestSteps steps={state.steps} />
        ) : (
          <Alert tone="info">The server ran the test but reported no steps.</Alert>
        )}
      </div>
    </Modal>
  )
}
