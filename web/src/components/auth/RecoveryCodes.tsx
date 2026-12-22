import { useState } from 'react'
import { Download } from 'lucide-react'
import { downloadText } from '../../lib/logFilter'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import CopyButton from '../ui/CopyButton'

interface Props {
  codes: string[]
  /** Shown after "I saved them" is ticked. */
  onDone?: () => void
  doneLabel?: string
}

/** One-time display of recovery codes: copy, download, confirm. */
export default function RecoveryCodes({ codes, onDone, doneLabel = 'Continue' }: Props) {
  const [saved, setSaved] = useState(false)
  const text = codes.join('\n')
  return (
    <div className="space-y-4">
      <Alert tone="warning" title="Save your recovery codes">
        If you lose your phone, each of these codes signs you in once. This is the only time they are shown.
      </Alert>
      <ul className="grid grid-cols-2 gap-x-4 gap-y-1.5 rounded-card border border-line bg-surface-sunken p-4 font-mono text-sm text-fg" aria-label="Recovery codes">
        {codes.map(c => <li key={c}>{c}</li>)}
      </ul>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="secondary" size="sm" leftIcon={<Download />} onClick={() => downloadText('avalok-recovery-codes.txt', `${text}\n`)}>
          Download
        </Button>
        <CopyButton value={text} label="Copy all codes" />
      </div>
      {onDone && (
        <>
          <Checkbox checked={saved} onChange={setSaved} label="I saved these codes somewhere safe" />
          <Button disabled={!saved} onClick={onDone}>{doneLabel}</Button>
        </>
      )}
    </div>
  )
}

