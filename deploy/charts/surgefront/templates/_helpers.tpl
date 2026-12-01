{{- define "surgefront.name" -}}
surgefront
{{- end -}}

{{- define "surgefront.labels" -}}
app.kubernetes.io/name: surgefront
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "surgefront.selectorLabels" -}}
app.kubernetes.io/name: surgefront
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
