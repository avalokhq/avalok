import { SlidersHorizontal } from 'lucide-react'
import Popover from '../ui/Popover'
import IconButton from '../ui/IconButton'
import SegmentedControl from '../ui/SegmentedControl'
import Checkbox, { Radio } from '../ui/Checkbox'
import Button from '../ui/Button'
import { Select } from '../ui/Input'
import { LOG_TEXT_SIZES, LOG_TIME_FORMATS, type LogTextSize, type TailPrefs } from '../../lib/tailParams'
import { formatLogTime, localTimeZone, type LogTimeFormat } from '../../lib/format'

let zoneList: string[] | undefined
/** Every IANA zone the browser knows, UTC excluded (it has its own entry). */
function allZones(): string[] {
  if (!zoneList) {
    try {
      zoneList = (Intl as unknown as { supportedValuesOf(k: string): string[] }).supportedValuesOf('timeZone').filter(z => z !== 'UTC')
    } catch {
      zoneList = []
    }
  }
  return zoneList
}

/** Time zone and format for log times. Changing the format resets a custom time column width so it fits. */
export function TimeSettings({ prefs, onChange }: { prefs: TailPrefs; onChange: (p: Partial<TailPrefs>) => void }) {
  const now = new Date().toISOString()
  const setFormat = (timeFormat: LogTimeFormat) => {
    const columns = { ...prefs.columns }
    delete columns.time
    onChange({ timeFormat, columns })
  }
  return (
    <div className="space-y-3">
      <Select value={prefs.timeZone} onChange={e => onChange({ timeZone: e.target.value })} aria-label="Time zone">
        <option value="local">Local ({localTimeZone()})</option>
        <option value="UTC">UTC</option>
        {allZones().map(z => <option key={z} value={z}>{z.replace(/_/g, ' ')}</option>)}
      </Select>
      <div className="flex flex-col gap-2" role="radiogroup" aria-label="Time format">
        {(Object.keys(LOG_TIME_FORMATS) as LogTimeFormat[]).map(f => (
          <Radio
            key={f}
            name="time-format"
            value={f}
            checked={prefs.timeFormat === f}
            onChange={() => setFormat(f)}
            label={LOG_TIME_FORMATS[f].label}
            description={<span className="font-mono">{formatLogTime(now, f, prefs.timeZone)}</span>}
          />
        ))}
      </div>
    </div>
  )
}

/** S / M / L / XL switch for log text. */
export function TextSizeControl({ value, onChange }: { value: LogTextSize; onChange: (v: LogTextSize) => void }) {
  return (
    <SegmentedControl
      size="sm"
      label="Text size"
      value={value}
      onChange={onChange}
      options={(Object.keys(LOG_TEXT_SIZES) as LogTextSize[]).map(k => ({ value: k, label: LOG_TEXT_SIZES[k].label, title: LOG_TEXT_SIZES[k].title }))}
    />
  )
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="space-y-2">
      <div className="text-xs font-medium text-fg-secondary">{title}</div>
      {children}
    </div>
  )
}

/** Per-pane "View" panel: text size, which columns show, wrap and striping. Settings are shared by every pane. */
export function LogViewOptions({ prefs, onChange, multiSource }: {
  prefs: TailPrefs
  onChange: (p: Partial<TailPrefs>) => void
  multiSource: boolean
}) {
  const customWidths = Object.keys(prefs.columns).length > 0
  return (
    <Popover
      label="View options"
      width={280}
      align="end"
      trigger={({ open, toggle }) => (
        <IconButton label="View options" active={open} onClick={toggle}>
          <SlidersHorizontal className="size-4" />
        </IconButton>
      )}
    >
      {() => (
        <div className="max-h-[75vh] space-y-4 overflow-y-auto p-3">
          <Group title="Text size">
            <TextSizeControl value={prefs.textSize} onChange={textSize => onChange({ textSize })} />
          </Group>
          <Group title="Columns">
            <div className="flex flex-col gap-2 text-sm">
              <Checkbox label="Line numbers" checked={prefs.lineNumbers} onChange={lineNumbers => onChange({ lineNumbers })} />
              <Checkbox label="Time" checked={prefs.timestamps} onChange={timestamps => onChange({ timestamps })} />
              <Checkbox label="Level" checked={prefs.levels} onChange={levels => onChange({ levels })} />
              <Checkbox
                label={multiSource ? 'Instance in source column' : 'Instance'}
                checked={prefs.instances}
                onChange={instances => onChange({ instances })}
              />
            </div>
            <p className="text-2xs text-fg-muted">Drag a column edge in the header to resize it; double-click to reset.</p>
            {customWidths && (
              <Button size="sm" variant="ghost" onClick={() => onChange({ columns: {} })}>Reset column widths</Button>
            )}
          </Group>
          <Group title="Time">
            <TimeSettings prefs={prefs} onChange={onChange} />
          </Group>
          <Group title="Lines">
            <div className="flex flex-col gap-2 text-sm">
              <Checkbox label="Wrap long lines" checked={prefs.wrap} onChange={wrap => onChange({ wrap })} />
              <Checkbox label="Striped rows" checked={prefs.zebra} onChange={zebra => onChange({ zebra })} />
            </div>
          </Group>
        </div>
      )}
    </Popover>
  )
}
