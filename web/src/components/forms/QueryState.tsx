import { RotateCw } from 'lucide-react'
import { errorMessage, ApiError } from '../../lib/api'
import Alert from '../ui/Alert'
import Button from '../ui/Button'

/** Standard error block for a failed load: message, optional server hint, Retry. */
export function ErrorAlert({ error, onRetry, title = "Couldn't load this", className }: { error: unknown; onRetry?: () => void; title?: string; className?: string }) {
  const hint = error instanceof ApiError ? error.hint : undefined
  return (
    <Alert
      tone="danger"
      title={title}
      className={className}
      action={onRetry && <Button size="sm" variant="secondary" leftIcon={<RotateCw />} onClick={onRetry}>Retry</Button>}
    >
      {errorMessage(error)}
      {hint && <div className="mt-1 text-fg-muted">{hint}</div>}
    </Alert>
  )
}
