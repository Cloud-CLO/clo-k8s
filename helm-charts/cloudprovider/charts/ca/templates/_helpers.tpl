{{/*
Expand the name of the chart.
*/}}
{{- define "ca.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "ca.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "ca.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "ca.labels" -}}
helm.sh/chart: {{ include "ca.chart" . }}
{{ include "ca.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "ca.selectorLabels" -}}
app.kubernetes.io/name: {{ include "ca.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "ca.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "ca.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Collect imagePullSecrets from global.imagePullSecret, global.imagePullSecrets, and local imagePullSecrets
*/}}
{{- define "ca.imagePullSecrets" -}}
{{- $secrets := list -}}
{{- if and .Values.global .Values.global.imagePullSecret .Values.global.imagePullSecret.create -}}
  {{- $secrets = append $secrets (default "clo-registry-cred" .Values.global.imagePullSecret.name) -}}
{{- end -}}
{{- if and .Values.global .Values.global.imagePullSecrets -}}
  {{- range .Values.global.imagePullSecrets -}}
    {{- if kindIs "string" . -}}
      {{- if . -}}
        {{- $secrets = append $secrets . -}}
      {{- end -}}
    {{- else if and (kindIs "map" .) .name -}}
      {{- $secrets = append $secrets .name -}}
    {{- end -}}
  {{- end -}}
{{- end -}}
{{- if .Values.imagePullSecrets -}}
  {{- range .Values.imagePullSecrets -}}
    {{- if kindIs "string" . -}}
      {{- if . -}}
        {{- $secrets = append $secrets . -}}
      {{- end -}}
    {{- else if and (kindIs "map" .) .name -}}
      {{- $secrets = append $secrets .name -}}
    {{- end -}}
  {{- end -}}
{{- end -}}
{{- $secrets = uniq $secrets -}}
{{- if $secrets -}}
imagePullSecrets:
{{- range $secrets }}
  - name: {{ . }}
{{- end }}
{{- end -}}
{{- end -}}
