{{/* ======================================================================
     Names
     ====================================================================== */}}

{{- define "avalok.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "avalok.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "avalok.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Common labels. Call with (dict "root" $ "component" "api"). */}}
{{- define "avalok.labels" -}}
helm.sh/chart: {{ include "avalok.chart" .root }}
{{ include "avalok.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
app.kubernetes.io/part-of: avalok
{{- with .root.Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "avalok.selectorLabels" -}}
app.kubernetes.io/name: {{ include "avalok.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
{{- if .component }}
app.kubernetes.io/component: {{ .component }}
{{- end }}
{{- end -}}

{{/* Labels for chart-wide resources without a component. */}}
{{- define "avalok.baseLabels" -}}
{{ include "avalok.labels" (dict "root" . "component" "") }}
{{- end -}}

{{/* ======================================================================
     Mode helpers
     ====================================================================== */}}

{{/* "true" in distributed mode, "" otherwise. */}}
{{- define "avalok.distributed" -}}
{{- if eq .Values.mode "distributed" -}}true{{- end -}}
{{- end -}}

{{/* Bundled NATS runs when enabled explicitly, or in distributed mode without an external url. */}}
{{- define "avalok.natsBundled" -}}
{{- if and (not .Values.nats.url) (or .Values.nats.enabled (eq .Values.mode "distributed")) -}}true{{- end -}}
{{- end -}}

{{- define "avalok.natsUrl" -}}
{{- if .Values.nats.url -}}
{{- .Values.nats.url -}}
{{- else -}}
{{- printf "nats://%s-nats.%s.svc:4222" (include "avalok.fullname" .) .Release.Namespace -}}
{{- end -}}
{{- end -}}

{{/* ======================================================================
     Image, URLs, names of dependent objects
     ====================================================================== */}}

{{- define "avalok.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}
{{- end -}}

{{- define "avalok.publicUrl" -}}
{{- if .Values.publicUrl -}}
{{- .Values.publicUrl | trimSuffix "/" -}}
{{- else if and .Values.ingress.enabled .Values.ingress.host -}}
{{- printf "%s://%s" (ternary "https" "http" .Values.ingress.tls.enabled) .Values.ingress.host -}}
{{- else if and .Values.gatewayAPI.enabled .Values.gatewayAPI.hostnames -}}
{{- printf "https://%s" (first .Values.gatewayAPI.hostnames) -}}
{{- end -}}
{{- end -}}

{{- define "avalok.secretName" -}}
{{- default (printf "%s-secrets" (include "avalok.fullname" .)) .Values.secrets.existingSecret -}}
{{- end -}}

{{- define "avalok.configSecretName" -}}
{{- printf "%s-config" (include "avalok.fullname" .) -}}
{{- end -}}

{{- define "avalok.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "avalok.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "avalok.postgresql.fullname" -}}
{{- printf "%s-postgresql" (include "avalok.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Secret + key holding the database password. */}}
{{- define "avalok.db.passwordSecret" -}}
{{- if .Values.postgresql.bundled.enabled -}}
{{- default (include "avalok.postgresql.fullname" .) .Values.postgresql.bundled.existingSecret -}}
{{- else -}}
{{- default (printf "%s-db" (include "avalok.fullname" .)) .Values.postgresql.external.existingSecret -}}
{{- end -}}
{{- end -}}

{{- define "avalok.db.passwordKey" -}}
{{- if .Values.postgresql.bundled.enabled -}}
{{- .Values.postgresql.bundled.passwordKey -}}
{{- else -}}
{{- .Values.postgresql.external.passwordKey -}}
{{- end -}}
{{- end -}}

{{/* ======================================================================
     Environment for Avalok containers. Call with (dict "root" $ "role" "api").
     ====================================================================== */}}

{{- define "avalok.env" -}}
{{- $root := .root -}}
{{- $v := $root.Values -}}
- name: AVALOK_ROLE
  value: {{ .role | quote }}
- name: AVALOK_CONFIG
  value: /etc/avalok/config.yaml
- name: POD_NAME
  valueFrom:
    fieldRef:
      fieldPath: metadata.name
- name: POD_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: POD_IP
  valueFrom:
    fieldRef:
      fieldPath: status.podIP
- name: AVALOK_HUB_ID
  value: "$(POD_NAME)"
- name: AVALOK_HUB_ADVERTISE_ADDR
  value: "$(POD_IP):9090"
{{- with (include "avalok.publicUrl" $root) }}
- name: AVALOK_PUBLIC_URL
  value: {{ . | quote }}
{{- end }}
- name: AVALOK_LOG_LEVEL
  value: {{ $v.config.logLevel | quote }}
- name: AVALOK_LOG_FORMAT
  value: {{ $v.config.logFormat | quote }}
- name: AVALOK_SECRETS_KEK
  valueFrom:
    secretKeyRef:
      name: {{ include "avalok.secretName" $root }}
      key: {{ $v.secrets.kekKey }}
- name: AVALOK_AUTH_BOOTSTRAP_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "avalok.secretName" $root }}
      key: {{ $v.secrets.adminPasswordKey }}
      optional: true
{{- if eq .role "all" }}
- name: AVALOK_BROKER_MODE
  value: memory
{{- else }}
- name: AVALOK_BROKER_MODE
  value: nats
- name: AVALOK_BROKER_NATS_URL
  value: {{ include "avalok.natsUrl" $root | quote }}
{{- end }}
- name: AVALOK_DATABASE_AUTO_MIGRATE
  value: {{ ternary "false" "true" $v.migrations.enabled | quote }}
{{ include "avalok.dbEnv" $root }}
{{- range $i, $p := $v.auth.oidc }}
{{- if and $p.clientSecret $p.clientSecret.existingSecret }}
- name: AVALOK_OIDC_{{ $i }}_CLIENT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ $p.clientSecret.existingSecret }}
      key: {{ default "client-secret" $p.clientSecret.key }}
{{- end }}
{{- end }}
{{- with $v.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/* Database connection env (also used by the migrate init container). */}}
{{- define "avalok.dbEnv" -}}
{{- $v := .Values -}}
{{- if $v.postgresql.bundled.enabled -}}
- name: AVALOK_DATABASE_HOST
  value: {{ include "avalok.postgresql.fullname" . | quote }}
- name: AVALOK_DATABASE_PORT
  value: "5432"
- name: AVALOK_DATABASE_NAME
  value: {{ $v.postgresql.bundled.database | quote }}
- name: AVALOK_DATABASE_USER
  value: {{ $v.postgresql.bundled.username | quote }}
- name: AVALOK_DATABASE_SSLMODE
  value: disable
- name: AVALOK_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "avalok.db.passwordSecret" . }}
      key: {{ include "avalok.db.passwordKey" . }}
{{- else if and $v.postgresql.external.existingSecret $v.postgresql.external.urlKey -}}
- name: AVALOK_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ $v.postgresql.external.existingSecret }}
      key: {{ $v.postgresql.external.urlKey }}
{{- else -}}
- name: AVALOK_DATABASE_HOST
  value: {{ $v.postgresql.external.host | quote }}
- name: AVALOK_DATABASE_PORT
  value: {{ $v.postgresql.external.port | quote }}
- name: AVALOK_DATABASE_NAME
  value: {{ $v.postgresql.external.database | quote }}
- name: AVALOK_DATABASE_USER
  value: {{ $v.postgresql.external.username | quote }}
- name: AVALOK_DATABASE_SSLMODE
  value: {{ $v.postgresql.external.sslmode | quote }}
- name: AVALOK_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "avalok.db.passwordSecret" . }}
      key: {{ include "avalok.db.passwordKey" . }}
{{- end }}
{{- if and (not $v.postgresql.bundled.enabled) $v.postgresql.external.sslRootCert.secretName }}
- name: AVALOK_DATABASE_SSLROOTCERT
  value: /etc/avalok/db-ca/{{ $v.postgresql.external.sslRootCert.key }}
{{- end }}
{{- end -}}

{{/* ======================================================================
     Pod template for every Avalok workload.
     Call with (dict "root" $ "component" "api" "role" "api" "tier" .Values.api)
     ====================================================================== */}}

{{- define "avalok.podTemplate" -}}
{{- $root := .root -}}
{{- $v := $root.Values -}}
{{- $tier := .tier -}}
{{- $sel := dict "root" $root "component" .component -}}
metadata:
  labels:
    {{- include "avalok.selectorLabels" $sel | nindent 4 }}
    avalok.io/server: "true"
    {{- if $v.workloadIdentity.azure.enabled }}
    azure.workload.identity/use: "true"
    {{- end }}
    {{- with $v.podLabels }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
    {{- with $tier.podLabels }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
  annotations:
    checksum/config: {{ include (print $root.Template.BasePath "/config-secret.yaml") $root | sha256sum }}
    kubectl.kubernetes.io/default-container: avalok
    {{- with $v.podAnnotations }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
    {{- with $tier.podAnnotations }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
spec:
  serviceAccountName: {{ include "avalok.serviceAccountName" $root }}
  automountServiceAccountToken: true
  enableServiceLinks: false
  {{- with $v.imagePullSecrets }}
  imagePullSecrets:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with $v.priorityClassName }}
  priorityClassName: {{ . }}
  {{- end }}
  terminationGracePeriodSeconds: {{ $v.terminationGracePeriodSeconds }}
  securityContext:
    {{- toYaml $v.podSecurityContext | nindent 4 }}
  {{- with (merge (deepCopy ($tier.nodeSelector | default dict)) ($v.nodeSelector | default dict)) }}
  nodeSelector:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with (concat ($v.tolerations | default list) ($tier.tolerations | default list)) }}
  tolerations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with (default $v.affinity $tier.affinity) }}
  affinity:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- if $v.topologySpreadConstraints }}
  topologySpreadConstraints:
    {{- toYaml $v.topologySpreadConstraints | nindent 4 }}
  {{- else if $v.defaultTopologySpread }}
  topologySpreadConstraints:
    - maxSkew: 1
      topologyKey: topology.kubernetes.io/zone
      whenUnsatisfiable: ScheduleAnyway
      labelSelector:
        matchLabels:
          {{- include "avalok.selectorLabels" $sel | nindent 10 }}
    - maxSkew: 1
      topologyKey: kubernetes.io/hostname
      whenUnsatisfiable: ScheduleAnyway
      labelSelector:
        matchLabels:
          {{- include "avalok.selectorLabels" $sel | nindent 10 }}
  {{- end }}
  {{- if $v.migrations.enabled }}
  initContainers:
    - name: migrate
      image: {{ include "avalok.image" $root }}
      imagePullPolicy: {{ $v.image.pullPolicy }}
      args: ["migrate", "--wait", {{ $v.migrations.wait | quote }}]
      env:
        - name: AVALOK_CONFIG
          value: /etc/avalok/config.yaml
        - name: AVALOK_LOG_FORMAT
          value: {{ $v.config.logFormat | quote }}
        - name: AVALOK_SECRETS_KEK
          valueFrom:
            secretKeyRef:
              name: {{ include "avalok.secretName" $root }}
              key: {{ $v.secrets.kekKey }}
        {{- include "avalok.dbEnv" $root | nindent 8 }}
        {{- with $v.extraEnv }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      {{- with $v.extraEnvFrom }}
      envFrom:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      securityContext:
        {{- toYaml $v.securityContext | nindent 8 }}
      resources:
        {{- toYaml $v.migrations.resources | nindent 8 }}
      volumeMounts:
        {{- include "avalok.volumeMounts" $root | nindent 8 }}
  {{- end }}
  containers:
    - name: avalok
      image: {{ include "avalok.image" $root }}
      imagePullPolicy: {{ $v.image.pullPolicy }}
      args: ["run"]
      ports:
        - name: http
          containerPort: 8080
          protocol: TCP
        - name: internal
          containerPort: 9090
          protocol: TCP
      env:
        {{- include "avalok.env" (dict "root" $root "role" .role) | nindent 8 }}
      {{- with $v.extraEnvFrom }}
      envFrom:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      startupProbe:
        httpGet:
          path: /livez
          port: internal
        periodSeconds: {{ $v.probes.startup.periodSeconds }}
        failureThreshold: {{ $v.probes.startup.failureThreshold }}
      livenessProbe:
        httpGet:
          path: /livez
          port: internal
        periodSeconds: {{ $v.probes.liveness.periodSeconds }}
        timeoutSeconds: {{ $v.probes.liveness.timeoutSeconds }}
        failureThreshold: {{ $v.probes.liveness.failureThreshold }}
      readinessProbe:
        httpGet:
          path: /readyz
          port: internal
        periodSeconds: {{ $v.probes.readiness.periodSeconds }}
        timeoutSeconds: {{ $v.probes.readiness.timeoutSeconds }}
        failureThreshold: {{ $v.probes.readiness.failureThreshold }}
      {{- /* The image is distroless (no shell, no sleep binary): the native sleep action needs Kubernetes 1.30+. */}}
      {{- if and (gt (int $v.preStopSleepSeconds) 0) (semverCompare ">=1.30-0" $root.Capabilities.KubeVersion.Version) }}
      lifecycle:
        preStop:
          sleep:
            seconds: {{ $v.preStopSleepSeconds }}
      {{- end }}
      securityContext:
        {{- toYaml $v.securityContext | nindent 8 }}
      resources:
        {{- toYaml $tier.resources | nindent 8 }}
      volumeMounts:
        {{- include "avalok.volumeMounts" $root | nindent 8 }}
  volumes:
    - name: tmp
      emptyDir:
        sizeLimit: {{ $v.tmpSizeLimit }}
    - name: config
      secret:
        secretName: {{ include "avalok.configSecretName" $root }}
    {{- if and (not $v.postgresql.bundled.enabled) $v.postgresql.external.sslRootCert.secretName }}
    - name: db-ca
      secret:
        secretName: {{ $v.postgresql.external.sslRootCert.secretName }}
    {{- end }}
    {{- range $v.auth.saml }}
    {{- if and .spCertificate .spCertificate.existingSecret }}
    - name: saml-{{ .id }}
      secret:
        secretName: {{ .spCertificate.existingSecret }}
    {{- end }}
    {{- end }}
    {{- with $v.extraVolumes }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
{{- end -}}

{{- define "avalok.volumeMounts" -}}
- name: tmp
  mountPath: /tmp
- name: config
  mountPath: /etc/avalok/config.yaml
  subPath: config.yaml
  readOnly: true
{{- if and (not .Values.postgresql.bundled.enabled) .Values.postgresql.external.sslRootCert.secretName }}
- name: db-ca
  mountPath: /etc/avalok/db-ca
  readOnly: true
{{- end }}
{{- range .Values.auth.saml }}
{{- if and .spCertificate .spCertificate.existingSecret }}
- name: saml-{{ .id }}
  mountPath: /etc/avalok/saml/{{ .id }}
  readOnly: true
{{- end }}
{{- end }}
{{- with .Values.extraVolumeMounts }}
{{ toYaml . }}
{{- end }}
{{- end -}}
