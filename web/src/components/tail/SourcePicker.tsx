import { Radio } from 'lucide-react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import SourceFinder from '../sources/SourceFinder'

interface Props {
  title: string
  description?: string
  /** Already shown; listed as checked and disabled. */
  exclude?: string[]
  confirmLabel: string
  onConfirm: (ids: string[]) => void
  onCancel: () => void
}

/** "Add sources to this pane" and "Open another pane": the source finder in a dialog. */
export default function SourcePickerDialog({ title, description, exclude, confirmLabel, onConfirm, onCancel }: Props) {
  return (
    <Modal title={title} description={description} onClose={onCancel} size="xl">
      <SourceFinder
        mode="multi"
        variant="dialog"
        exclude={exclude}
        autoFocus
        actions={selected => (
          <>
            <Button variant="ghost" onClick={onCancel}>Cancel</Button>
            <Button leftIcon={<Radio />} disabled={selected.length === 0} onClick={() => onConfirm(selected.map(s => s.id))}>
              {confirmLabel}
            </Button>
          </>
        )}
      />
    </Modal>
  )
}
