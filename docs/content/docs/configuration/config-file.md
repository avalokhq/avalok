---
weight: 330
title: "Config File"
description: "Configure Avalok with a YAML file, reference environment variables with ${VAR}, and load secrets from files."
icon: "description"
---

# The YAML Config File

Environment variables are enough for most installs. A config file is useful when:

- you configure **SSO providers** (they have many fields and can't be set as single environment variables);
- you want the whole configuration in one reviewed file in git;
- you have long lists, such as many admin groups or trusted proxy ranges.

The Helm chart writes this file for you from its values. With Docker and Podman you write it yourself.

## Step 1: Write the file

Every key is optional; anything you leave out keeps its default. Keys match the *YAML key* column of the [reference]({{< relref "/docs/configuration/reference" >}}).

```yaml
# /etc/avalok/config.yaml
role: all

server:
  public_url: https://avalok.example.com
  trusted_proxies: [10.0.0.0/8]
  shutdown_grace: 25s

database:
  host: db.example.com
  port: 5432
  name: avalok
  user: avalok
  password: ${DB_PASSWORD}          # taken from the environment at load time
  sslmode: require
  max_conns: 20

secrets:
  kek: ${AVALOK_KEK}

auth:
  local: true
  session_ttl: 12h
  idle_timeout: 2h
  admin_groups: [platform-admins]
  admin_emails: [alice@example.com]
  auto_create_users: true

  oidc:
    - id: entra
      display_name: Microsoft
      issuer: https://login.microsoftonline.com/00000000-0000-0000-0000-000000000000/v2.0
      client_id: 11111111-1111-1111-1111-111111111111
      client_secret: ${ENTRA_CLIENT_SECRET}
      scopes: [openid, profile, email]
      groups_claim: groups
      email_claim: email
      trust_email: true               # Entra sends no email_verified; only if users can't change their email

  saml:
    - id: okta-saml
      display_name: Okta
      metadata_url: https://example.okta.com/app/exk123abc/sso/saml/metadata
      groups_attribute: groups
      email_attribute: email
      name_attribute: displayName
      trust_email: true               # SAML has no verified flag; only if users can't change their email

hub:
  buffer_lines: 5000
  idle_timeout: 60s

worker:
  audit_retention: 2160h

log:
  level: info
  format: json

limits:
  streams_per_user: 50
  max_download_mb: 2048
```

## Step 2: Tell Avalok where it is

Set `AVALOK_CONFIG` to the file's path inside the container.

**Docker Compose:** mount the file and set the variable, in a `compose.override.yaml` next to `compose.yaml`:

```yaml
services:
  avalok:
    volumes:
      - ./config.yaml:/etc/avalok/config.yaml:ro
    environment:
      AVALOK_CONFIG: /etc/avalok/config.yaml
```

**Podman Quadlet:** add to the `[Container]` section of `avalok.container`:

```ini
Volume=/etc/avalok/config.yaml:/etc/avalok/config.yaml:ro,Z
Environment=AVALOK_CONFIG=/etc/avalok/config.yaml
```

**Helm:** don't write the file yourself. Set values instead; the chart renders the file into a ConfigMap and mounts it. See [Helm values]({{< relref "/docs/configuration/helm-values" >}}).

## Step 3: Restart and check

```bash
docker compose up -d
docker compose exec avalok /avalok doctor
```

If the file has a mistake, Avalok exits at startup with `parse config file /etc/avalok/config.yaml: ...` and the line number.

## Order of precedence

From lowest to highest:

1. Built-in defaults.
2. The config file.
3. `AVALOK_*` environment variables (and their `_FILE` variants).

So `AVALOK_LOG_LEVEL=debug` in the environment overrides `log.level: info` in the file. This is handy for temporary debugging without editing the file.

## `${VAR}` references

Anywhere in the file, `${NAME}` is replaced with the value of the environment variable `NAME` **before** the YAML is parsed. This keeps secrets out of the file:

```yaml
database:
  password: ${DB_PASSWORD}
```

Rules:

- Only the braced form `${NAME}` is expanded. A bare `$NAME` is left alone, because passwords and regular expressions often contain `$`.
- A variable that isn't set becomes an empty string. Avalok's validation then reports the missing value, for example a missing KEK.
- There are no defaults (`${X:-default}` is not supported).
- Quote the value if the secret might contain YAML special characters: `password: "${DB_PASSWORD}"`.

## Secrets from files (`_FILE`)

For settings that have an environment variable, append `_FILE` to read the value from a file:

```bash
AVALOK_SECRETS_KEK_FILE=/run/secrets/avalok_kek
AVALOK_DATABASE_PASSWORD_FILE=/run/secrets/db_password
AVALOK_AUTH_BOOTSTRAP_PASSWORD_FILE=/run/secrets/admin_password
```

The file is read once at startup; a trailing newline is stripped. This works with:

- **Docker secrets** (mounted under `/run/secrets/`);
- **Kubernetes Secrets** mounted as volumes;
- **Vault Agent** or the **Secrets Store CSI driver**, which write secrets to files.

Example with Compose secrets:

```yaml
services:
  avalok:
    secrets: [avalok_kek]
    environment:
      AVALOK_SECRETS_KEK_FILE: /run/secrets/avalok_kek
secrets:
  avalok_kek:
    file: ./secrets/kek.txt
```

## Settings that are not in the file

Some settings live in the database and are edited in the UI by admins under **Admin → Settings**:

| Setting | What it does |
|---|---|
| Organisation name | Shown in the header and on the sign-in page. |
| Login banner | Text shown on the sign-in page, for example an acceptable-use notice. |
| Default tail lines | How many history lines a new live tail shows (default 500, max 5,000). |
| Session lifetime / idle timeout | The UI values used for new sessions. |
| Local login enabled | Whether the username/password form is offered. `AVALOK_AUTH_LOCAL=false` always wins. |

SSO providers created in **Admin → Single sign-on** are stored in the database too. Providers from the config file are marked **managed** and are read-only in the UI.
