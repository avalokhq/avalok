---
weight: 420
title: "SAML"
description: "Sign in with SAML 2.0: generic setup plus step-by-step guides for Microsoft Entra ID, Okta and ADFS."
icon: "verified_user"
---

# Single Sign-On with SAML

Use SAML 2.0 when your IdP or your security team prefers it over OIDC, for example with ADFS. Avalok acts as the **service provider (SP)**. Sign-in is started from Avalok (SP-initiated), and the IdP's assertions must be signed.

{{% alert context="info" %}}
**What you'll need**

- Avalok running with `AVALOK_PUBLIC_URL` set to its final address, for example `https://avalok.example.com`.
- Admin rights in your IdP.
- A short **provider ID** for Avalok, for example `okta-saml`, `entra-saml` or `adfs`. It becomes part of every SAML URL, so don't change it later.

Time: 15 minutes.
{{% /alert %}}

## The values you'll exchange

**You give the IdP:**

| IdP calls it | Value | Example |
|---|---|---|
| ACS URL / Reply URL / Single sign-on URL | `<PUBLIC_URL>/auth/sso/<id>/acs` | `https://avalok.example.com/auth/sso/okta-saml/acs` |
| Entity ID / Identifier / Audience URI | `<PUBLIC_URL>/auth/sso/<id>/metadata` | `https://avalok.example.com/auth/sso/okta-saml/metadata` |
| SP metadata URL (if the IdP can import it) | `<PUBLIC_URL>/auth/sso/<id>/metadata` | same as the Entity ID |
| Name ID format | Email address | `urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress` |

The metadata URL works as soon as you save the provider in Avalok. Many IdPs can read everything above from it, so in practice you often only paste that one URL.

**The IdP gives you:** its **metadata**, either as a URL (best: certificate rollovers are picked up automatically) or as an XML file.

**Attributes** to send, so Avalok knows who the user is:

| Attribute | Used for | Default attribute name in Avalok |
|---|---|---|
| Email | The user's identity | auto-detected (`email`, `mail`, Entra ID/ADFS claim URIs), else the Name ID; set with `email_attribute` |
| Display name | Shown in the UI and audit log | auto-detected (`displayName`, `name`, `cn`, Entra ID's claim URI); set with `name_attribute` |
| Groups | Matching teams and admin groups | auto-detected (`groups`, `memberOf`, Entra ID's groups claim URI, …); set with `groups_attribute` |
| Roles | Matching teams and admin groups, exactly like groups | auto-detected (Entra ID's role claim URI, `roles`, `role`); set with `roles_attribute` |

Leave the attribute names empty and Avalok finds the usual names, including Entra ID's long claim URIs. When you set one, only that attribute is read. Groups and roles are merged, so a team's **IdP groups** (and `AVALOK_AUTH_ADMIN_GROUPS`) can list either.

## Provider settings

The same fields appear in **Admin → Single sign-on → Add provider → SAML** and in the config file under `auth.saml`.

| Field (YAML key) | Required | What it is | Example |
|---|---|---|---|
| `id` | Yes | Short, stable ID used in the URLs above. | `okta-saml` |
| `display_name` | No | Text on the sign-in button. | `Okta` |
| `metadata_url` | One of the two | URL of the IdP's metadata. Avalok re-reads it, so certificate rollovers just work. | `https://example.okta.com/app/exk.../sso/saml/metadata` |
| `metadata_xml` | One of the two | The IdP metadata pasted as XML, when there is no URL (common with ADFS behind a firewall). You must update it yourself when the IdP certificate changes. | `<EntityDescriptor ...>` |
| `entity_id` | No | Avalok's own Entity ID. Leave empty to use `<PUBLIC_URL>/auth/sso/<id>/metadata`. Set it only if the IdP already has the app registered with another identifier. | `urn:avalok:prod` |
| `email_attribute` | No | Attribute holding the email. Leave empty to auto-detect. If no email attribute is found, the Name ID is used. | `email` |
| `name_attribute` | No | Attribute holding the display name. Leave empty to auto-detect. | `displayName` |
| `groups_attribute` | No | Attribute holding the groups (one value per group). Leave empty to auto-detect. | `groups` |
| `roles_attribute` | No | Attribute holding app roles. Leave empty to auto-detect. Roles are matched exactly like groups. | `roles` |
| `sign_requests` | No | Sign the authentication requests Avalok sends. Only needed if the IdP requires signed requests. | `false` |
| `sp_certificate` | With `sign_requests` | PEM certificate Avalok signs with. Published in the SP metadata. | `-----BEGIN CERTIFICATE-----...` |
| `sp_private_key` | With `sign_requests` | PEM private key for that certificate. In YAML, use `${VAR}`. | `${SAML_SP_KEY}` |

Create a signing pair, if you need one:

```bash
openssl req -x509 -newkey rsa:2048 -sha256 -days 1095 -nodes \
  -subj "/CN=avalok" -keyout sp.key -out sp.crt
```

Example config file:

```yaml
auth:
  saml:
    - id: okta-saml
      display_name: Okta
      metadata_url: https://example.okta.com/app/exk123abc/sso/saml/metadata
      email_attribute: email
      name_attribute: displayName
      groups_attribute: groups
```

---

## Microsoft Entra ID

1. **Microsoft Entra ID → Enterprise applications → New application → Create your own application**. Name it `Avalok`, choose **Integrate any other application you don't find in the gallery (Non-gallery)**, then **Create**.
2. **Single sign-on → SAML**.
3. **Basic SAML Configuration → Edit:**
   - **Identifier (Entity ID):** `https://avalok.example.com/auth/sso/entra-saml/metadata`
   - **Reply URL (Assertion Consumer Service URL):** `https://avalok.example.com/auth/sso/entra-saml/acs`
   - Leave **Sign on URL**, **Relay State** and **Logout URL** empty. **Save**.
4. **Attributes & Claims:** the **Unique User Identifier (Name ID)** defaults to `user.userprincipalname`. Change it to `user.mail` if your UPNs are not email addresses.
5. **SAML Certificates:** copy the **App Federation Metadata Url**.
6. **Users and groups:** assign who may sign in.
7. Decide how Entra tells Avalok who belongs where. **App roles** are recommended:
   - **App roles (recommended).** Go to **App registrations → All applications → Avalok → App roles → Create app role**. For example, display name `Avalok admins`, allowed member types **Users/Groups**, value `Avalok.Admin`. Then, under **Enterprise applications → Avalok → Users and groups**, assign users or groups to that role. Entra sends the role values in the `http://schemas.microsoft.com/ws/2008/06/identity/claims/role` attribute, which Avalok reads automatically.
   - **Groups.** Under **Attributes & Claims → Add a group claim**, choose **Groups assigned to the application** (best for large tenants) or **Security groups**, source attribute **Group ID**.
8. In Avalok, add a SAML provider:

| Field | Value |
|---|---|
| ID | `entra-saml` |
| Metadata URL | the App Federation Metadata Url |
| Email, name, groups and roles attributes | leave empty (auto-detected) |

Then put the role values (`Avalok.Admin`) or group object IDs in a team's **IdP groups**, or in `AVALOK_AUTH_ADMIN_GROUPS` to make people admins.

{{% alert context="warning" %}}
**Groups from Entra ID are object IDs, and can go missing.** Cloud groups arrive as GUIDs such as `0b7e3a52-...`, not names. A user in more than 150 groups gets no groups at all: Entra sends a link to Microsoft Graph instead, which Avalok does not follow. Avalok warns about this in the user's **Sign-in details**. App roles avoid both problems: they arrive by value and only roles for this app are sent.
{{% /alert %}}

---

## Okta

1. **Applications → Applications → Create App Integration → SAML 2.0 → Next**.
2. **App name:** `Avalok`. **Next**.
3. **Configure SAML:**
   - **Single sign-on URL:** `https://avalok.example.com/auth/sso/okta-saml/acs`. Keep **Use this for Recipient URL and Destination URL** ticked.
   - **Audience URI (SP Entity ID):** `https://avalok.example.com/auth/sso/okta-saml/metadata`
   - **Name ID format:** `EmailAddress`. **Application username:** `Email`.
   - **Attribute Statements:** `email` → `user.email`, `displayName` → `user.displayName`.
   - **Group Attribute Statements:** name `groups`, filter **Matches regex** `.*` (or narrower, such as `^avalok-.*`).
4. **Next → Finish**.
5. On the **Sign On** tab, copy the **Metadata URL**.
6. **Assignments:** assign people or groups.
7. In Avalok, add a SAML provider with ID `okta-saml`, that metadata URL, `email_attribute: email`, `name_attribute: displayName` and `groups_attribute: groups`.

---

## ADFS (Active Directory Federation Services)

### Step 1: Add the relying party trust

1. Open **AD FS Management → Relying Party Trusts → Add Relying Party Trust**. Choose **Claims aware**.
2. **Select Data Source:**
   - If ADFS can reach Avalok: **Import data about the relying party published online**, and enter `https://avalok.example.com/auth/sso/adfs/metadata`.
   - Otherwise: **Enter data about the relying party manually**. Then on the **Configure URL** page tick **Enable support for the SAML 2.0 WebSSO protocol** and enter `https://avalok.example.com/auth/sso/adfs/acs`. On **Configure Identifiers**, add `https://avalok.example.com/auth/sso/adfs/metadata`.
3. **Display name:** `Avalok`. Choose an access control policy, for example **Permit specific group**. Finish.

### Step 2: Add claim rules

Open **Edit Claim Issuance Policy** on the new trust:

1. **Add Rule → Send LDAP Attributes as Claims.** Name it `Avalok attributes`, attribute store **Active Directory**:

   | LDAP attribute | Outgoing claim type |
   |---|---|
   | `E-Mail-Addresses` | `E-Mail Address` |
   | `Display-Name` | `Name` |
   | `Token-Groups - Unqualified Names` | `Group` |

2. **Add Rule → Transform an Incoming Claim.** Incoming **E-Mail Address**, outgoing **Name ID**, format **Email**.

### Step 3: Add it to Avalok

| Field | Value |
|---|---|
| ID | `adfs` |
| Metadata URL | `https://adfs.example.com/FederationMetadata/2007-06/FederationMetadata.xml` (or paste the XML) |
| Email attribute | `http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress` |
| Name attribute | `http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name` |
| Groups attribute | `http://schemas.xmlsoap.org/claims/Group` |

With **Unqualified Names**, groups arrive as plain names such as `Avalok-Payments`. Use those names in teams.

{{% alert context="info" %}}
ADFS signs assertions with its **token-signing certificate**, which ADFS rolls over every year by default. With a metadata URL Avalok picks up the new certificate automatically. With pasted XML, paste the new metadata after each rollover, or sign-ins fail with `sso_failed`.
{{% /alert %}}

---

## Verify

1. In Avalok, open the provider and click **Test**. It fetches the metadata and checks the IdP certificate is valid and not about to expire.
2. Open a private window and click **Sign in with ...**.
3. As an admin, open **Admin → Users**, select the user and open the **Sign-in details** tab. It lists every attribute the IdP sent at the last sign-in, which ones Avalok used for groups and roles, and warnings such as missing attributes or Entra ID's group overage. If groups weren't picked up, copy the right attribute name from here into the provider's settings.

If sign-in fails, the [SSO troubleshooting]({{< relref "/docs/troubleshooting/sso" >}}) page lists the common SAML errors: clock skew, audience mismatch, unsigned assertions and wrong ACS URLs.
