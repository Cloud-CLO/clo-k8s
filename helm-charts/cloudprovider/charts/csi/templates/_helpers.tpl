{{/*
Expand the name of the chart.
*/}}
{{- define "csi.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "csi.fullname" -}}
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
{{- define "csi.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "csi.labels" -}}
helm.sh/chart: {{ include "csi.chart" . }}
{{ include "csi.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "csi.selectorLabels" -}}
app.kubernetes.io/name: {{ include "csi.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "csi.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "csi.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Collect imagePullSecrets from global.imagePullSecret, global.imagePullSecrets, and local imagePullSecrets
*/}}
{{- define "csi.imagePullSecrets" -}}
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
