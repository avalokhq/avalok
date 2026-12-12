---
weight: 220
title: "Amazon EKS"
description: "Install Avalok on EKS with IRSA or Pod Identity, an ALB ingress and RDS for PostgreSQL."
icon: "cloud_circle"
---

# Install on Amazon EKS

This guide adds the AWS-specific pieces to the generic [Kubernetes install]({{< relref "/docs/install/kubernetes" >}}):

- an **IAM role** for Avalok, through **IRSA** or **EKS Pod Identity**, so it can read S3 and other EKS clusters without access keys;
- an **Application Load Balancer** through the AWS Load Balancer Controller;
- **Amazon RDS for PostgreSQL** as the database (optional, recommended for production).

{{% alert context="info" %}}
**What you'll need**

- An EKS cluster (1.27+), and `kubectl` pointing at it.
- The AWS CLI v2 and `eksctl`, signed in as someone who can create IAM roles and policies.
- Helm 3.12+.
- For the ALB: the [AWS Load Balancer Controller](https://kubernetes-sigs.github.io/aws-load-balancer-controller/) installed, a DNS name (for example `avalok.example.com`) and an ACM certificate for it.
- For RDS: a VPC subnet group the database can use, reachable from the cluster's nodes.

Time: 30 to 45 minutes.
{{% /alert %}}

Set these shell variables first. Every command below uses them:

```bash
export CLUSTER=prod-eu-1
export REGION=eu-west-1
export ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
export NAMESPACE=avalok
export SA=avalok          # the ServiceAccount the chart creates
export HOST=avalok.example.com
```

## Step 1: Create the IAM policy

This policy lets Avalok list and read log objects in S3 and look up EKS clusters. Narrow the `Resource` lines to the buckets you actually use.

```bash
cat > avalok-policy.json <<'EOF'
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListBucketsForBrowsing",
      "Effect": "Allow",
      "Action": ["s3:ListAllMyBuckets", "s3:GetBucketLocation"],
      "Resource": "*"
    },
    {
      "Sid": "ListLogBuckets",
      "Effect": "Allow",
      "Action": ["s3:ListBucket"],
      "Resource": ["arn:aws:s3:::my-app-logs", "arn:aws:s3:::my-alb-logs"]
    },
    {
      "Sid": "ReadLogObjects",
      "Effect": "Allow",
      "Action": ["s3:GetObject"],
      "Resource": ["arn:aws:s3:::my-app-logs/*", "arn:aws:s3:::my-alb-logs/*"]
    },
    {
      "Sid": "FindEksClusters",
      "Effect": "Allow",
      "Action": ["eks:DescribeCluster", "eks:ListClusters"],
      "Resource": "*"
    }
  ]
}
EOF

aws iam create-policy --policy-name AvalokReadLogs --policy-document file://avalok-policy.json
```

If your buckets use SSE-KMS with a customer-managed key, also allow `kms:Decrypt` on that key.

`s3:ListAllMyBuckets` is optional. Without it, Avalok can't list your buckets in **Add sources**, and you type the bucket name instead.

## Step 2: Give Avalok an IAM role

Choose **one** of IRSA or Pod Identity. Pod Identity is simpler on new clusters; IRSA works everywhere.

### Option A: IRSA (IAM Roles for Service Accounts)

1. Make sure the cluster has an IAM OIDC provider:

   ```bash
   eksctl utils associate-iam-oidc-provider --cluster "$CLUSTER" --region "$REGION" --approve
   ```

2. Create the role, trusted only by Avalok's ServiceAccount. `--role-only` creates the IAM role without creating the ServiceAccount, because the Helm chart creates that:

   ```bash
   eksctl create iamserviceaccount \
     --cluster "$CLUSTER" --region "$REGION" \
     --namespace "$NAMESPACE" --name "$SA" \
     --role-name avalok \
     --attach-policy-arn "arn:aws:iam::${ACCOUNT_ID}:policy/AvalokReadLogs" \
     --role-only --approve
   ```

3. Note the role ARN: `arn:aws:iam::<ACCOUNT_ID>:role/avalok`. You'll put it in the Helm values in Step 5.

If you prefer to create the role by hand, its trust policy looks like this (replace the OIDC ID, which you get from `aws eks describe-cluster --name $CLUSTER --query cluster.identity.oidc.issuer`):

```json
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Principal": { "Federated": "arn:aws:iam::111122223333:oidc-provider/oidc.eks.eu-west-1.amazonaws.com/id/EXAMPLED539D4633E53DE1B71EXAMPLE" },
    "Action": "sts:AssumeRoleWithWebIdentity",
    "Condition": {
      "StringEquals": {
        "oidc.eks.eu-west-1.amazonaws.com/id/EXAMPLED539D4633E53DE1B71EXAMPLE:sub": "system:serviceaccount:avalok:avalok",
        "oidc.eks.eu-west-1.amazonaws.com/id/EXAMPLED539D4633E53DE1B71EXAMPLE:aud": "sts.amazonaws.com"
      }
    }
  }]
}
```

The `sub` must be exactly `system:serviceaccount:<namespace>:<serviceaccount>`. A typo here is the most common cause of `AccessDenied` / "not authorized to perform sts:AssumeRoleWithWebIdentity".

### Option B: EKS Pod Identity

1. Install the Pod Identity Agent add-on (once per cluster):

   ```bash
   aws eks create-addon --cluster-name "$CLUSTER" --addon-name eks-pod-identity-agent --region "$REGION"
   ```

2. Create a role that trusts the Pod Identity service:

   ```bash
   cat > pod-identity-trust.json <<'EOF'
   {
     "Version": "2012-10-17",
     "Statement": [{
       "Effect": "Allow",
       "Principal": { "Service": "pods.eks.amazonaws.com" },
       "Action": ["sts:AssumeRole", "sts:TagSession"]
     }]
   }
   EOF
   aws iam create-role --role-name avalok --assume-role-policy-document file://pod-identity-trust.json
   aws iam attach-role-policy --role-name avalok \
     --policy-arn "arn:aws:iam::${ACCOUNT_ID}:policy/AvalokReadLogs"
   ```

3. Associate the role with Avalok's ServiceAccount:

   ```bash
   aws eks create-pod-identity-association \
     --cluster-name "$CLUSTER" --region "$REGION" \
     --namespace "$NAMESPACE" --service-account "$SA" \
     --role-arn "arn:aws:iam::${ACCOUNT_ID}:role/avalok"
   ```

With Pod Identity you do **not** annotate the ServiceAccount.

## Step 3: (Optional) Let Avalok read other EKS clusters

Avalok reads the cluster it runs in through its own ServiceAccount and the chart's ClusterRole. To read **other** EKS clusters directly with the same IAM role, give the role read access in each of them with an EKS access entry:

```bash
OTHER=prod-us-1
aws eks create-access-entry --cluster-name "$OTHER" --region "$REGION" \
  --principal-arn "arn:aws:iam::${ACCOUNT_ID}:role/avalok"

aws eks associate-access-policy --cluster-name "$OTHER" --region "$REGION" \
  --principal-arn "arn:aws:iam::${ACCOUNT_ID}:role/avalok" \
  --policy-arn arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy \
  --access-scope type=cluster
```

`AmazonEKSViewPolicy` allows reading pods and pod logs. To limit it to some namespaces, use `--access-scope type=namespace,namespaces=payments,checkout`.

Then in Avalok add a **Kubernetes** connection with **Authentication: Amazon EKS**, **Cluster name** `prod-us-1` and **AWS region** `eu-west-1`. Avalok looks up the API server address and CA itself.

The cluster must allow API access through the `API` or `API_AND_CONFIG_MAP` authentication mode (`aws eks describe-cluster --name $OTHER --query cluster.accessConfig`). If its API endpoint is private and not reachable from Avalok's VPC, use the [cluster-mode agent]({{< relref "/docs/sources/kubernetes" >}}#remote-clusters-with-the-agent) instead.

## Step 4: (Optional) Create an RDS for PostgreSQL database

The bundled PostgreSQL is fine to start. For production, RDS gives you automated backups, Multi-AZ and patching.

1. Create a security group that allows PostgreSQL from the cluster:

   ```bash
   VPC_ID=$(aws eks describe-cluster --name "$CLUSTER" --region "$REGION" --query cluster.resourcesVpcConfig.vpcId --output text)
   CLUSTER_SG=$(aws eks describe-cluster --name "$CLUSTER" --region "$REGION" --query cluster.resourcesVpcConfig.clusterSecurityGroupId --output text)
   DB_SG=$(aws ec2 create-security-group --group-name avalok-db --description "Avalok PostgreSQL" \
     --vpc-id "$VPC_ID" --region "$REGION" --query GroupId --output text)
   aws ec2 authorize-security-group-ingress --group-id "$DB_SG" --region "$REGION" \
     --protocol tcp --port 5432 --source-group "$CLUSTER_SG"
   ```

2. Create the database (adjust the instance class and subnet group to your environment):

   ```bash
   DB_PASSWORD=$(openssl rand -hex 24)
   aws rds create-db-instance --region "$REGION" \
     --db-instance-identifier avalok \
     --engine postgres --engine-version 17 \
     --db-instance-class db.t4g.medium --allocated-storage 20 --storage-type gp3 \
     --master-username avalok --master-user-password "$DB_PASSWORD" \
     --db-name avalok \
     --vpc-security-group-ids "$DB_SG" \
     --db-subnet-group-name my-private-subnets \
     --multi-az --backup-retention-period 7 --no-publicly-accessible
   aws rds wait db-instance-available --db-instance-identifier avalok --region "$REGION"
   aws rds describe-db-instances --db-instance-identifier avalok --region "$REGION" \
     --query 'DBInstances[0].Endpoint.Address' --output text
   ```

3. Store the password in a Kubernetes Secret:

   ```bash
   kubectl create namespace "$NAMESPACE"
   kubectl -n "$NAMESPACE" create secret generic avalok-db --from-literal=password="$DB_PASSWORD"
   ```

Avalok needs the `pg_trgm` extension. It is available on RDS and the migration creates it automatically, because the master user can create extensions.

## Step 5: Write the values file

```yaml
# values-eks.yaml
publicUrl: https://avalok.example.com

# The chart creates the ServiceAccount "avalok" (for a release named avalok).
workloadIdentity:
  aws:
    # IRSA only: adds the eks.amazonaws.com/role-arn annotation.
    # Leave empty when using EKS Pod Identity.
    roleArn: arn:aws:iam::111122223333:role/avalok

ingress:
  enabled: true
  className: alb
  host: avalok.example.com
  annotations:
    alb.ingress.kubernetes.io/scheme: internet-facing        # or "internal"
    alb.ingress.kubernetes.io/target-type: ip
    alb.ingress.kubernetes.io/listen-ports: '[{"HTTPS":443}]'
    alb.ingress.kubernetes.io/certificate-arn: arn:aws:acm:eu-west-1:111122223333:certificate/abcd-1234
    alb.ingress.kubernetes.io/ssl-policy: ELBSecurityPolicy-TLS13-1-2-2021-06
    alb.ingress.kubernetes.io/healthcheck-path: /healthz
    # Keep live-tail and agent WebSockets open (default is 60 s):
    alb.ingress.kubernetes.io/load-balancer-attributes: idle_timeout.timeout_seconds=3600
  tls:
    enabled: false   # TLS terminates on the ALB with the ACM certificate

# Remove this block to use the bundled PostgreSQL.
postgresql:
  bundled:
    enabled: false
  external:
    host: avalok.abcdefghij.eu-west-1.rds.amazonaws.com
    port: 5432
    database: avalok
    username: avalok
    existingSecret: avalok-db
    sslmode: require
```

## Step 6: Install

```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok \
  -n "$NAMESPACE" --create-namespace -f values-eks.yaml

kubectl -n "$NAMESPACE" rollout status deploy/avalok
kubectl -n "$NAMESPACE" get ingress avalok
```

The ingress `ADDRESS` column shows the ALB's DNS name after a minute or two. Create a DNS record (Route 53 alias or CNAME) from `avalok.example.com` to it.

## Step 7: Verify

1. Get the admin password:

   ```bash
   kubectl -n "$NAMESPACE" get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
   ```

2. Sign in at `https://avalok.example.com` and open **Admin → Diagnostics**. All checks should be green.
3. Check that the IAM role is picked up:

   ```bash
   kubectl -n "$NAMESPACE" exec deploy/avalok -- /avalok doctor
   ```

   The output includes the AWS identity Avalok sees. It should be the `avalok` role, not the node role.
4. Add an S3 connection with **Authentication: Default credential chain**, click **Test**, and every step should pass. See [S3]({{< relref "/docs/sources/s3" >}}).

## Next steps

- [Configure SSO]({{< relref "/docs/authentication/overview" >}}), for example with [Entra ID or Okta]({{< relref "/docs/authentication/oidc" >}}).
- Roll the agent out to EC2 with [SSM Run Command]({{< relref "/docs/sources/vm-agent" >}}#ec2-at-scale-with-ssm-run-command).
- For 100+ users, switch to [distributed mode]({{< relref "/docs/operations/scaling-and-sizing" >}}).
