import { useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ShieldAlert } from 'lucide-react'
import { ApiError, api, errorMessage, itemsOf } from '../../lib/api'
import { cn } from '../../lib/cn'
import { invalidate, setQueryData, useQuery } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { GLOBAL_ROLE_LABEL, GLOBAL_ROLES } from '../../lib/roles'
import type { SecuritySettings, Settings } from '../../lib/types'
import Checkbox from '../ui/Checkbox'
import SegmentedControl from '../ui/SegmentedControl'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import Card from '../ui/Card'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Input, { Textarea } from '../ui/Input'
import Section from '../ui/Section'
import SettingsRow from '../ui/SettingsRow'
import Skeleton from '../ui/Skeleton'
import Toggle from '../ui/Toggle'
import type { AdminTab } from './adminHelpers'
import { LockoutDescription } from './signInWarning'
import {
  NUMBER_LIMITS, SECURITY_SETTING_IDS, SETTING_IDS, draftToSettings, resolveSettingId, sameDraft, sameSecurity, settingsToDraft, validateSettings,
  type SettingsDraft,
} from './settingsForm'

function FieldError({ id, message }: { id: string; message?: string }) {
  if (!message) return null
  return <p id={id} className="mt-1.5 text-xs text-danger">{message}</p>
}

export default function SettingsTab({ onNavigate }: { onNavigate: (tab: AdminTab) => void }) {
  const toast = useToast()
  const confirm = useConfirm()
  const [params] = useSearchParams()
  const settingsQ = useQuery(['settings'], api.getSettings)
  const securityQ = useQuery(['settings', 'security'], api.getSecuritySettings)
  const canWrite = useCapabilities().can('settings.write')
  const [secEdits, setSecEdits] = useState<SecuritySettings | null>(null)
  const sec = secEdits ?? securityQ.data ?? null
  const providersQ = useQuery(['auth-providers'], api.listAuthProviders)
  const ssoEnabled = useMemo(() => itemsOf(providersQ.data).filter(p => p.enabled).length, [providersQ.data])

  const base = useMemo(() => (settingsQ.data ? settingsToDraft(settingsQ.data) : null), [settingsQ.data])
  // Local edits; null means "showing the saved values", so fresh server data shows through until someone edits.
  const [edits, setEdits] = useState<SettingsDraft | null>(null)
  const d = edits ?? base
  const [saving, setSaving] = useState(false)
  const [showErrors, setShowErrors] = useState(false)
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({})
  const [highlight, setHighlight] = useState<string | null>(null)
  const handledFocus = useRef<string | null>(null)

  // ?focus=<settingId>: scroll the row into view and blink it once the form is rendered.
  const focus = resolveSettingId(params.get('focus') ?? params.get('setting'))
  useEffect(() => {
    if (!focus || !d || !sec || handledFocus.current === focus) return
    const el = document.querySelector<HTMLElement>(`[data-setting-id="${focus}"]`)
    if (!el) return
    handledFocus.current = focus
    el.scrollIntoView({ block: 'center', behavior: 'smooth' })
    el.querySelector<HTMLElement>('input,textarea,button,select')?.focus({ preventScroll: true })
    setHighlight(focus)
    const t = window.setTimeout(() => setHighlight(null), 2400)
    return () => window.clearTimeout(t)
  }, [focus, d, sec])

  if (settingsQ.error) return <ErrorAlert error={settingsQ.error} onRetry={settingsQ.refetch} title="Couldn't load settings" />
  if (securityQ.error) return <ErrorAlert error={securityQ.error} onRetry={securityQ.refetch} title="Couldn't load security settings" />
  if (!d || !base || !sec || !securityQ.data) {
    return (
      <div className="flex flex-col gap-6" aria-busy>
        <Skeleton.Card />
        <Skeleton.Card />
      </div>
    )
  }

  const draft = d
  const security = sec
  const secDirty = !sameSecurity(security, securityQ.data)
  const mainDirty = !sameDraft(draft, base)
  const dirty = mainDirty || secDirty
  const setSec = (patch: Partial<SecuritySettings>) => setSecEdits({ ...security, ...patch })
  const toggleMFARole = (role: SecuritySettings['require_mfa_roles'][number], on: boolean) =>
    setSec({ require_mfa_roles: on ? [...new Set([...security.require_mfa_roles, role])] : security.require_mfa_roles.filter(r => r !== role) })
  const clientErrors = validateSettings(draft)
  const err = (k: keyof Settings) => (showErrors ? clientErrors[k] : undefined) ?? serverErrors[k]
  const set = <K extends keyof SettingsDraft>(k: K, v: SettingsDraft[K]) => {
    setEdits({ ...draft, [k]: v })
    if (serverErrors[k]) {
      setServerErrors(prev => {
        const next = { ...prev }
        delete next[k]
        return next
      })
    }
  }
  const lockout = !draft.local_login_enabled && !providersQ.loading && ssoEnabled === 0

  async function save() {
    setShowErrors(true)
    if (Object.keys(clientErrors).length > 0) {
      toast.error('Check the highlighted settings')
      return
    }
    if (lockout && base?.local_login_enabled && !(await confirm({
      title: 'Turn off local login with no SSO enabled?',
      description: 'Nobody will be able to sign in from the browser, including you once your session ends. Recovery then needs server access (AVALOK_AUTH_LOCAL=true or avalok admin reset-password).',
      confirmLabel: 'Turn off anyway',
      danger: true,
    }))) return
    if (!lockout && base?.local_login_enabled && !draft.local_login_enabled) {
      // Count the people who only have a password; they lose access when local sign-in goes off.
      const summary = await api.signInSummary().catch(() => null)
      if (summary && summary.password_only > 0 && !(await confirm({
        title: 'Turn off local sign-in?',
        description: (
          <LockoutDescription
            count={summary.password_only}
            kind="password_only"
            lead="Passwords stop working; people sign in through SSO only."
            fix="Add a sign-in for them first (open the user, then Add sign-in) or they can't get back in."
          />
        ),
        confirmLabel: 'Turn off anyway',
        danger: true,
      }))) return
    }
    setSaving(true)
    setServerErrors({})
    try {
      if (mainDirty) {
        const saved = await api.updateSettings(draftToSettings(draft))
        setQueryData<Settings>(['settings'], () => saved)
        setEdits(null)
      }
      if (secDirty) {
        const saved = await api.updateSecuritySettings(security)
        setQueryData<SecuritySettings>(['settings', 'security'], () => saved)
        setSecEdits(null)
        invalidate('roles')
      }
      setShowErrors(false)
      invalidate('settings', 'auth-options', 'diagnostics')
      toast.success('Settings saved')
    } catch (e) {
      if (e instanceof ApiError && Object.keys(e.fieldErrors).length > 0) {
        setServerErrors(e.fieldErrors)
        toast.error('Some settings were rejected', e.detail || undefined)
      } else {
        toast.error("Couldn't save settings", errorMessage(e))
      }
    } finally {
      setSaving(false)
    }
  }

  function discard() {
    setEdits(null)
    setSecEdits(null)
    setShowErrors(false)
    setServerErrors({})
  }

  const numberInput = (k: keyof typeof NUMBER_LIMITS, unit: string) => {
    const id = `setting-${SETTING_IDS[k]}`
    const e = err(k)
    return (
      <div className="w-44">
        <div className="flex items-center gap-2">
          <Input
            id={id}
            type="number"
            inputMode="numeric"
            min={NUMBER_LIMITS[k].min}
            max={NUMBER_LIMITS[k].max}
            step={1}
            value={draft[k]}
            onChange={ev => set(k, ev.target.value)}
            invalid={!!e}
            aria-describedby={e ? `${id}-err` : undefined}
            className="tabular-nums"
          />
          <span className="shrink-0 text-xs text-fg-muted">{unit}</span>
        </div>
        <FieldError id={`${id}-err`} message={e} />
      </div>
    )
  }

  return (
    <form
      onSubmit={e => { e.preventDefault(); void save() }}
      className="flex flex-col gap-8"
      aria-label="Organization settings"
    >
      {/* Auditors see the same page; a disabled fieldset makes every control read-only. */}
      <fieldset disabled={!canWrite} className="flex min-w-0 flex-col gap-8">
      <Section title="Organization" description="How Avalok presents itself to everyone in your organization.">
        <Card padding="none"><div className="px-5">
          <SettingsRow
            settingId={SETTING_IDS.org_name}
            highlight={highlight === SETTING_IDS.org_name}
            label={<label htmlFor="setting-org-name">Organization name</label>}
            description="Shown in the sidebar and on the sign-in page."
          >
            <div className="w-72">
              <Input id="setting-org-name" value={draft.org_name} onChange={e => set('org_name', e.target.value)} placeholder="Acme" invalid={!!err('org_name')} />
              <FieldError id="setting-org-name-err" message={err('org_name')} />
            </div>
          </SettingsRow>
          <SettingsRow
            settingId={SETTING_IDS.login_banner}
            highlight={highlight === SETTING_IDS.login_banner}
            label={<label htmlFor="setting-login-banner">Sign-in banner</label>}
            description="Shown on the sign-in page, e.g. an acceptable-use notice. Plain text; leave empty for none."
          >
            <div className="w-96 max-w-full">
              <Textarea
                id="setting-login-banner"
                rows={3}
                value={draft.login_banner}
                onChange={e => set('login_banner', e.target.value)}
                placeholder="Authorized use only. Activity is logged."
                invalid={!!err('login_banner')}
              />
              <FieldError id="setting-login-banner-err" message={err('login_banner')} />
            </div>
          </SettingsRow>
        </div></Card>
      </Section>

      <Section title="Live tail" description="Defaults for everyone; people can still change them while viewing logs.">
        <Card padding="none"><div className="px-5">
          <SettingsRow
            settingId={SETTING_IDS.default_tail_lines}
            highlight={highlight === SETTING_IDS.default_tail_lines}
            label={<label htmlFor="setting-default-tail-lines">Initial history</label>}
            description={`Lines of history loaded when a tail starts (${NUMBER_LIMITS.default_tail_lines.min}–${NUMBER_LIMITS.default_tail_lines.max.toLocaleString()}).`}
          >
            {numberInput('default_tail_lines', 'lines')}
          </SettingsRow>
        </div></Card>
      </Section>

      <Section title="Sign-in and sessions" description="Changes apply to new sign-ins; existing sessions keep their current limits.">
        <Card padding="none"><div className="px-5">
          <SettingsRow
            settingId={SETTING_IDS.session_ttl_hours}
            highlight={highlight === SETTING_IDS.session_ttl_hours}
            label={<label htmlFor="setting-session-ttl">Session lifetime</label>}
            description="People must sign in again after this long, even if they're active."
          >
            {numberInput('session_ttl_hours', 'hours')}
          </SettingsRow>
          <SettingsRow
            settingId={SETTING_IDS.idle_timeout_minutes}
            highlight={highlight === SETTING_IDS.idle_timeout_minutes}
            label={<label htmlFor="setting-idle-timeout">Idle sign-out</label>}
            description="Sign people out after this long without any activity."
          >
            {numberInput('idle_timeout_minutes', 'minutes')}
          </SettingsRow>
          <SettingsRow
            settingId={SETTING_IDS.local_login_enabled}
            highlight={highlight === SETTING_IDS.local_login_enabled}
            label="Local sign-in"
            description="Allow local users (the built-in admin and anyone added under Users) to sign in with a username and password. Turn off once SSO works to force everyone through your IdP."
          >
            <Toggle label="Local sign-in" checked={draft.local_login_enabled} onChange={v => set('local_login_enabled', v)} />
          </SettingsRow>
        </div></Card>
        {lockout && (
          <Alert
            tone="warning"
            className="mt-4"
            title="No one will be able to sign in from the browser"
            action={<Button size="sm" variant="secondary" onClick={() => onNavigate('sso')}>Set up single sign-on</Button>}
          >
            Local sign-in is off and no single sign-on provider is enabled. If your session ends, recovery needs server access:
            set <code className="font-mono">AVALOK_AUTH_LOCAL=true</code> and restart, or run{' '}
            <code className="font-mono">avalok admin reset-password</code>. This break-glass path always stays available to whoever runs the server.
          </Alert>
        )}
        {!draft.local_login_enabled && !lockout && (
          <p className="mt-3 flex items-center gap-1.5 text-xs text-fg-muted">
            <ShieldAlert className="size-3.5" aria-hidden />
            Break-glass: whoever runs the server can turn local sign-in back on with <code className="font-mono">AVALOK_AUTH_LOCAL=true</code>.
          </p>
        )}
      </Section>

      <Section title="Security" description="Who can become an admin, who must use two-factor authentication, and how single sign-on finds existing accounts.">
        <Card padding="none"><div className="px-5">
          <SettingsRow
            settingId={SECURITY_SETTING_IDS.admin_registration}
            highlight={highlight === SECURITY_SETTING_IDS.admin_registration}
            label="Admin registration"
            description="When blocked, nobody can be added or invited as an admin, and single sign-on can't hand out admin to new people. Promote an existing, active user instead (with two-factor on, if admins require it)."
          >
            <SegmentedControl
              label="Admin registration"
              value={security.admin_registration}
              onChange={v => setSec({ admin_registration: v })}
              options={[{ value: 'blocked', label: 'Blocked', disabled: !canWrite }, { value: 'allowed', label: 'Allowed', disabled: !canWrite }]}
            />
          </SettingsRow>
          <SettingsRow
            settingId={SECURITY_SETTING_IDS.require_mfa_roles}
            highlight={highlight === SECURITY_SETTING_IDS.require_mfa_roles}
            label="Require two-factor authentication"
            description="Local users with these roles must set up an authenticator app at their next sign-in. None are required until you pick them; Admin and Auditor are a good start. Single sign-on users rely on your IdP's own two-factor."
          >
            <div className="grid grid-cols-2 gap-x-6 gap-y-2">
              {GLOBAL_ROLES.map(role => (
                <Checkbox
                  key={role}
                  label={GLOBAL_ROLE_LABEL[role]}
                  disabled={!canWrite}
                  checked={security.require_mfa_roles.includes(role)}
                  onChange={on => toggleMFARole(role, on)}
                />
              ))}
            </div>
          </SettingsRow>
          <SettingsRow
            settingId={SECURITY_SETTING_IDS.link_by_email}
            highlight={highlight === SECURITY_SETTING_IDS.link_by_email}
            label="Link single sign-on by email"
            description="When someone signs in with SSO for the first time and a user with the same email already exists, sign them into that account. Admin accounts are never linked automatically; their owners link SSO from their profile."
          >
            <Toggle label="Link single sign-on by email" checked={security.link_by_email} disabled={!canWrite} onChange={v => setSec({ link_by_email: v })} />
          </SettingsRow>
        </div></Card>
      </Section>
      </fieldset>

      {canWrite && <div
        className={cn(
          'sticky bottom-0 z-10 -mx-1 flex items-center justify-between gap-3 rounded-card border border-line bg-surface px-4 py-3 shadow-md',
          !dirty && 'shadow-sm',
        )}
      >
        <span className="text-sm text-fg-secondary" aria-live="polite">
          {dirty ? 'You have unsaved changes.' : 'All changes saved.'}
        </span>
        <div className="flex items-center gap-2">
          <Button variant="ghost" disabled={!dirty || saving} onClick={discard}>Discard</Button>
          <Button type="submit" disabled={!dirty} loading={saving}>Save changes</Button>
        </div>
      </div>}
    </form>
  )
}
