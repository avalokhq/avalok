---
weight: 120
title: "Quick Start"
description: "Run Avalok with one command, sign in, connect a cluster or a bucket and tail your first logs."
icon: "bolt"
---

# Quick Start

In about five minutes you will run Avalok on one machine with Docker or Podman, sign in as the built-in admin, connect a Kubernetes cluster or an S3 bucket, and watch live logs in your browser.

{{% alert context="info" %}}
**What you'll need**

- A Linux or macOS machine (or a Windows machine with WSL 2) with **Docker** (with the Compose plugin) or **Podman** (with `podman compose` or `podman-compose`).
- `curl` and about 1 GB of free memory.
- Something to tail: a Kubernetes cluster you can reach with a kubeconfig, or an S3 bucket with log files and an access key that can read it.

The install script needs no other tools. It does not need root when your user can run Docker or Podman.
{{% /alert %}}

## Step 1: Install with one command

Run:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh
```

The script:

1. Detects Docker or Podman.
2. Asks a couple of questions (press Enter to accept the defaults), such as the public URL.
3. Creates an install folder (`/opt/avalok` as root, `~/avalok` otherwise) with a `compose.yaml` and a `.env` file. It generates a random database password, a random encryption key (the "KEK") and a random admin password, and writes them to `.env`.
4. Starts PostgreSQL and Avalok on a private container network. Only Avalok's web port is published.
5. Waits until Avalok reports healthy. If it doesn't within 3 minutes, it prints the likely cause and the fix.
6. Prints the URL and the admin password.

At the end you'll see something like:

```text
  Avalok is running!

  Open:       http://192.168.1.20:8080
  Username:   admin
  Password:   hT9v-Q2mx-81Lw-ZpRk
  Settings:   /home/you/avalok/.env

  Next steps
   1. Back up /home/you/avalok/.env (it holds the encryption key for stored credentials).
   ...
```

The password is applied on the very first start only. Change it later from your profile.

{{% alert context="warning" %}}
**Back up the `.env` file.** It contains `AVALOK_SECRETS_KEK`, the key that encrypts every credential you save in Avalok. If you lose it, you have to re-enter all credentials. See [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}).
{{% /alert %}}

Useful flags, all optional:

| Flag | What it does | Example |
|---|---|---|
| `--port` | Publishes Avalok on a different host port. | `--port 9000` |
| `--public-url` | The URL people will type in their browser. Needed for SSO and agents. | `--public-url https://logs.example.com` |
| `--runtime` | Forces `docker`, `podman` or `quadlet` (Podman systemd units). | `--runtime podman` |
| `--dir` | Where to put `compose.yaml` and `.env`. | `--dir /srv/avalok` |
| `--yes` | Never asks questions; uses the flags and defaults. | `--yes` |

To pass flags through the pipe, use `sh -s --`:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --port 9000
```

All flags are listed in [Install with Docker]({{< relref "/docs/install/docker" >}}).

## Step 2: Sign in

1. Open the URL the script printed next to **Open:**, for example `http://192.168.1.20:8080`.
2. Sign in with username `admin` and the password from the script output.
3. Avalok opens the **Catalog**. It is empty, because nothing is connected yet.

Lost the password? Run `docker compose exec avalok /avalok admin reset-password` in the install folder. See [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}).

## Step 3: Connect something to tail

Pick **one** of the two options below.

### Option A: a Kubernetes cluster (kubeconfig)

1. In Avalok, go to **Fleet → Connections → Add connection** and choose **Kubernetes**.
2. Enter a **Name**, for example `dev-cluster`.
3. Set **Connection mode** to **kubeconfig**.
4. Paste the contents of a kubeconfig file that can read pods and pod logs. Keep it to a single context.
5. Click **Test**. Each step (reach the API server, authenticate, list namespaces, read pods) should show a green tick. If a step fails, its hint tells you what to fix.
6. Click **Save**.
7. Tell Avalok which workloads to show. Either:
   - click **Add sources**, browse to a namespace and tick the deployments you want, or
   - annotate a workload so Avalok discovers it on its own within about 30 seconds:

     ```bash
     kubectl -n default annotate deployment/my-api avalok.io/enabled="true"
     ```

{{% alert context="info" %}}
The Docker install can't use `localhost` in a kubeconfig. Inside the container, `localhost` is the container itself, not your machine. For a local kind, minikube or Docker Desktop cluster, change the server address in the kubeconfig to `host.docker.internal` (Docker) or `host.containers.internal` (Podman). See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}) for a simple explanation of container networking: the same rules apply here.
{{% /alert %}}

### Option B: an S3 bucket

1. Go to **Fleet → Connections → Add connection** and choose **Amazon S3**.
2. Enter a **Name**, for example `app-logs`, and the **Region** of the bucket, for example `eu-west-1` (optional: when empty, Avalok uses `AWS_REGION` or `us-east-1`).
3. On a Docker or Podman host, set **Authentication** to **Access keys** and paste an access key ID and secret access key that have `s3:ListBucket` and `s3:GetObject` on the bucket. On EKS with IRSA or Pod Identity, keep **IAM role (recommended)** instead; see [S3]({{< relref "/docs/sources/s3" >}}).
4. Click **Test**, then **Save**.
5. Click **Add sources**, open the bucket, pick a prefix that contains log files (for example `app/prod/`), and click **Import**.

## Step 4: Tail

1. Go to the **Catalog**. Your new service appears with a health dot.
2. Click the service, then click **Tail** on a source.
3. Lines appear immediately: first the recent history, then new lines as they are written.
4. Try the toolbar: type in the filter box to highlight matching lines, click **Pause** (or click into the lines) to stop following while new lines collect below, or open a second source in a split pane.

For an object-storage source, you can also open **Files** to browse the bucket, read a file page by page, or search inside it.

## Next steps

- Learn the vocabulary: [Concepts]({{< relref "/docs/getting-started/concepts" >}}).
- Let your colleagues sign in with SSO: [Authentication]({{< relref "/docs/authentication/overview" >}}).
- Decide who can see which logs: group sources into [Products]({{< relref "/docs/using/products" >}}), then give teams access with [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).
- Install the agent on a VM: [VM agent]({{< relref "/docs/sources/vm-agent" >}}).
- Move to production on Kubernetes: [Install on Kubernetes]({{< relref "/docs/install/kubernetes" >}}).
