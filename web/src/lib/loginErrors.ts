// Plain-language text for `/login?error=<code>&message=<detail>` redirects from the auth endpoints.

export interface LoginErrorText {
  tone: 'danger' | 'warning' | 'info'
  title: string
  body: string
}

export function loginErrorText(code: string, message?: string | null): LoginErrorText {
  switch (code) {
    case 'no_access':
      return {
        tone: 'warning',
        title: "You're signed in, but there's nothing to show yet",
        body: "You signed in, but your account isn't in any team yet. Ask an Avalok admin to map your group.",
      }
    case 'disabled':
      return { tone: 'danger', title: 'Your account is disabled', body: 'An Avalok admin disabled this account. Ask them to re-enable it.' }
    case 'session_expired':
      return { tone: 'info', title: 'Your session ended', body: 'Sign in again to pick up where you left off.' }
    case 'state_mismatch':
    case 'invalid_state':
      return { tone: 'warning', title: 'The sign-in link expired', body: 'Sign-in took too long or was opened in another tab. Try again.' }
    case 'provider_disabled':
      return { tone: 'danger', title: 'This sign-in option is turned off', body: 'Use another option below, or ask an Avalok admin.' }
    case 'link_required':
      return {
        tone: 'warning',
        title: 'You already have an Avalok account',
        body: 'An account with your email exists, but it can\'t be linked automatically. Sign in with its username and password, then link single sign-on under Profile → Security.',
      }
    case 'link_conflict':
      return {
        tone: 'danger',
        title: 'That sign-in belongs to someone else',
        body: 'This single sign-on account is already linked to another Avalok user. Ask an Avalok admin to unlink it first.',
      }
    case 'local_disabled':
      return { tone: 'danger', title: 'Local sign-in is turned off', body: 'Use single sign-on instead.' }
    case 'sso_failed':
    case 'idp_error':
      return {
        tone: 'danger',
        title: 'Your identity provider rejected the sign-in',
        body: message || 'Try again. If it keeps failing, an Avalok admin can test the provider under Admin → Single sign-on.',
      }
    default:
      return { tone: 'danger', title: 'Sign-in failed', body: message || 'Something went wrong while signing you in. Try again.' }
  }
}
