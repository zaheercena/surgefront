{{- define "observability.labels" -}}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/part-of: surgefront
{{- end -}}

{{- define "observability.prometheusLabels" -}}
app.kubernetes.io/name: prometheus
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "observability.grafanaLabels" -}}
app.kubernetes.io/name: grafana
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "observability.prometheusConfig" -}}
global:
  scrape_interval: {{ .Values.scrape.interval }}
scrape_configs:
{{- if .Values.scrape.inCluster.enabled }}
  - job_name: surgefront
    metrics_path: {{ .Values.scrape.inCluster.path | quote }}
    static_configs:
      - targets:
          - {{ printf "%s.%s.svc:%v" .Values.scrape.inCluster.service .Values.scrape.inCluster.namespace .Values.scrape.inCluster.port | quote }}
{{- if .Values.scrape.bearerTokenSecret.name }}
    authorization:
      type: Bearer
      credentials_file: /etc/surgefront/token
{{- end }}
{{- end }}
{{- range $i, $target := .Values.scrape.external }}
  - job_name: {{ printf "surgefront-external-%d" $i | quote }}
    scheme: {{ required "scrape.external.scheme is required" $target.scheme | quote }}
    metrics_path: {{ required "scrape.external.path is required" $target.path | quote }}
    static_configs:
      - targets:
          - {{ printf "%s:%v" (required "scrape.external.host is required" $target.host) (required "scrape.external.port is required" $target.port) | quote }}
{{- if $.Values.scrape.bearerTokenSecret.name }}
    authorization:
      type: Bearer
      credentials_file: /etc/surgefront/token
{{- end }}
{{- end }}
{{- end -}}
