{{- define "avalok-agent.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "avalok-agent.fullname" -}}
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

{{- define "avalok-agent.selectorLabels" -}}
app.kubernetes.io/name: {{ include "avalok-agent.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "avalok-agent.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "avalok-agent.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: avalok
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "avalok-agent.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}
{{- end -}}

{{- define "avalok-agent.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "avalok-agent.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "avalok-agent.tokenSecret" -}}
{{- default (printf "%s-token" (include "avalok-agent.fullname" .)) .Values.existingSecret -}}
{{- end -}}

{{- define "avalok-agent.stateSecret" -}}
{{- default (printf "%s-state" (include "avalok-agent.fullname" .)) .Values.stateSecretName -}}
{{- end -}}

{{/* labels map -> "k=v,k2=v2" (sorted, stable) */}}
{{- define "avalok-agent.labelString" -}}
{{- $out := list -}}
{{- range $k := keys .Values.labels | sortAlpha -}}
{{- $out = append $out (printf "%s=%v" $k (index $.Values.labels $k)) -}}
{{- end -}}
{{- join "," $out -}}
{{- end -}}
