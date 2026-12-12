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
        // The server's message names the groups and roles your IdP sent, which the admin needs.
        body: message
          ? message.charAt(0).toUpperCase() + message.slice(1)
          : "You signed in, but your account isn't in any team yet. Ask an Avalok admin to map your group or role.",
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
