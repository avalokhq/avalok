// Step-by-step IdP setup guides. Text between backticks renders as copyable-looking code.
// Kept in sync with docs/content/docs/authentication/oidc.md.
import type { SsoUrls } from './adminHelpers'

export interface Guide {
  id: string
  name: string
  /** Optional warning shown above the steps. */
  note?: string
  steps: string[]
  /** Values to type into Avalok, as label → value. */
  avalok?: [string, string][]
}

export function oidcGuides(u: SsoUrls): Guide[] {
  return [
    {
      id: 'entra',
      name: 'Microsoft Entra ID',
      steps: [
        'Azure portal → **Microsoft Entra ID → App registrations → New registration**. Name `Avalok`, account type "this organizational directory only".',
        `Redirect URI: platform **Web**, value \`${u.redirect}\`. Click **Register**, then copy the **Application (client) ID** and **Directory (tenant) ID**.`,
        '**Certificates & secrets → New client secret**. Copy the secret **Value** (not the Secret ID). Note its expiry date: SSO stops working when it expires.',
        '**Token configuration → Add groups claim** → tick **Security groups** (or **Groups assigned to the application** in large tenants). Entra sends group object IDs (GUIDs): use those in teams.',
        'Optional: **Token configuration → Add optional claim → ID → email**, or set the email claim to `preferred_username`.',
        'Optional, app roles (arrive by name, no 200-group limit): **App roles → Create app role**, e.g. value `Avalok.Admin`, then assign it under **Enterprise applications → Users and groups**. Entra sends them in the `roles` claim, which Avalok reads automatically.',
      ],
      avalok: [
        ['Issuer URL', 'https://login.microsoftonline.com/<tenant-id>/v2.0'],
        ['Scopes', 'openid profile email'],
        ['Groups claim', 'groups'],
      ],
    },
    {
      id: 'okta',
      name: 'Okta',
      steps: [
        'Admin Console → **Applications → Create App Integration** → **OIDC - OpenID Connect** + **Web Application**.',
        `Grant type **Authorization Code**. Sign-in redirect URI: \`${u.redirect}\`. Choose who may use it under **Assignments**, then **Save**.`,
        'Copy the **Client ID** and **Client secret** from the **General** tab.',
        '**Sign On** tab → **OpenID Connect ID Token → Edit** → Groups claim type **Filter**, name `groups`, **Matches regex** `.*` (or narrower, e.g. `^avalok-.*`).',
        'Using a custom authorization server? Add the `groups` claim there and use its issuer, e.g. `https://example.okta.com/oauth2/default`.',
      ],
      avalok: [
        ['Issuer URL', 'https://<your-org>.okta.com'],
        ['Scopes', 'openid profile email groups'],
        ['Groups claim', 'groups'],
      ],
    },
    {
      id: 'google',
      name: 'Google Workspace',
      note: 'Google\'s OIDC does not send groups. People can sign in, but match no team by group. Grant access by adding their emails as direct team members, or use SAML (which can send group membership) instead.',
      steps: [
        'Google Cloud console → **APIs & Services → OAuth consent screen** → User type **Internal**. Add the scopes `openid`, `email` and `profile`.',
        '**Credentials → Create credentials → OAuth client ID** → Application type **Web application**.',
        `Authorized redirect URI: \`${u.redirect}\`. Click **Create** and copy the client ID and secret.`,
      ],
      avalok: [
        ['Issuer URL', 'https://accounts.google.com'],
        ['Scopes', 'openid profile email'],
      ],
    },
    {
      id: 'keycloak',
      name: 'Keycloak',
      steps: [
        'Admin console → your realm → **Clients → Create client** → type **OpenID Connect**, Client ID `avalok`.',
        '**Client authentication** On, **Standard flow** On, **Direct access grants** Off.',
        `Valid redirect URIs: \`${u.redirect}\`. Save, then copy the secret from the **Credentials** tab.`,
        '**Client scopes → avalok-dedicated → Add mapper → By configuration → Group Membership**: name `groups`, Token Claim Name `groups`, **Full group path Off**, **Add to ID token On**.',
      ],
      avalok: [
        ['Issuer URL', 'https://<keycloak-host>/realms/<realm>'],
        ['Scopes', 'openid profile email'],
        ['Groups claim', 'groups'],
      ],
    },
  ]
}

export function samlGuides(u: SsoUrls): Guide[] {
  return [
    {
      id: 'entra',
      name: 'Microsoft Entra ID',
      note: 'Groups arrive as object IDs (GUIDs), and users in more than 150 groups get none at all. App roles avoid both: they arrive by name and are matched like groups.',
      steps: [
        'Azure portal → **Microsoft Entra ID → Enterprise applications → New application → Create your own application** → "Integrate any other application (non-gallery)".',
        '**Single sign-on → SAML → Basic SAML Configuration → Edit**.',
        `Identifier (Entity ID): \`${u.entity}\`. Reply URL (Assertion Consumer Service URL): \`${u.acs}\`. Leave Sign on URL empty.`,
        'Copy the **App Federation Metadata Url** from the **SAML Certificates** section into "IdP metadata URL" here.',
        '**Users and groups → Add user/group**: assign the people or groups who may sign in.',
        'Recommended, app roles: **App registrations → (same app) → App roles → Create app role**, e.g. display name `Avalok admins`, value `Avalok.Admin`, allowed member types **Users/Groups**. Then assign roles under **Enterprise applications → Users and groups**. Entra sends them as the role claim automatically.',
        'Or groups: **Attributes & Claims → Add a group claim** → **Groups assigned to the application** (best for large tenants) or **Security groups**.',
        'Put a role value (`Avalok.Admin`) or group object ID in a team\'s **IdP groups**, or in `AVALOK_AUTH_ADMIN_GROUPS` to make people admins.',
      ],
      avalok: [
        ['IdP metadata URL', 'https://login.microsoftonline.com/<tenant-id>/federationmetadata/2007-06/federationmetadata.xml?appid=<app-id>'],
        ['Groups attribute', 'leave blank (auto-detect)'],
        ['Roles attribute', 'leave blank (auto-detect)'],
      ],
    },
    {
      id: 'okta',
      name: 'Okta',
      steps: [
        'Admin Console → **Applications → Create App Integration → SAML 2.0**.',
        `Single sign-on URL: \`${u.acs}\`. Audience URI (SP Entity ID): \`${u.entity}\`. Name ID format **EmailAddress**.`,
        '**Group Attribute Statements**: name `groups`, filter **Matches regex** `.*`.',
        'After saving, copy the **Metadata URL** from the **Sign On** tab into "IdP metadata URL" below.',
      ],
    },
    {
      id: 'google',
      name: 'Google Workspace',
      steps: [
        'Admin console → **Apps → Web and mobile apps → Add app → Add custom SAML app**.',
        'Download the **IdP metadata** file and paste its XML into "IdP metadata XML" below.',
        `ACS URL: \`${u.acs}\`. Entity ID: \`${u.entity}\`. Name ID format **EMAIL**, Name ID **Basic Information > Primary email**.`,
        '**Attribute mapping → Group membership**: pick the groups to send, app attribute `groups`.',
        'Turn the app **On** for the right organizational units.',
      ],
    },
    {
      id: 'keycloak',
      name: 'Keycloak',
      steps: [
        `Admin console → your realm → **Clients → Create client** → type **SAML**, Client ID \`${u.entity}\`.`,
        `Valid redirect URIs: \`${u.acs}\`. Name ID format **email**.`,
        '**Client scopes → dedicated scope → Add mapper → By configuration → Group list**: attribute name `groups`, **Full group path Off**.',
        'IdP metadata URL: `https://<keycloak-host>/realms/<realm>/protocol/saml/descriptor`.',
      ],
    },
  ]
}
