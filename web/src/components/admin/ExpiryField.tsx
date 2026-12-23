// A date field for account and grant expiry. The value is an ISO timestamp (end of the picked
// day, local time) or '' for no expiry.
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import { dateToExpiry, expiryToDate, minExpiryDate } from '../../lib/expiry'

interface Props {
  id: string
  label?: string
  /** ISO timestamp or ''. */
  value: string
  onChange: (iso: string) => void
  required?: boolean
  error?: string
  help?: React.ReactNode
  disabled?: boolean
}

export default function ExpiryField({ id, label = 'Expires', value, onChange, required, error, help, disabled }: Props) {
  return (
    <FormField label={label} htmlFor={id} required={required} hint={required ? undefined : 'optional'} error={error} help={help}>
      <Input
        id={id}
        type="date"
        min={minExpiryDate()}
        value={expiryToDate(value)}
        onChange={e => onChange(dateToExpiry(e.target.value))}
        invalid={!!error}
        disabled={disabled}
      />
    </FormField>
  )
}
