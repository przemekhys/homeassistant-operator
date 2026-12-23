{{/*
Expand the name of the chart.
*/}}
{{- define "homeassistant-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "homeassistant-operator.fullname" -}}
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
Create chart label.
*/}}
{{- define "homeassistant-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels.
*/}}
{{- define "homeassistant-operator.labels" -}}
helm.sh/chart: {{ include "homeassistant-operator.chart" . }}
{{ include "homeassistant-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels.
*/}}
{{- define "homeassistant-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "homeassistant-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Service account name.
*/}}
{{- define "homeassistant-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "homeassistant-operator.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Operator image reference.
*/}}
{{- define "homeassistant-operator.image" -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion }}
{{- printf "%s:%s" .Values.image.repository $tag }}
{{- end }}

{{/*
Webhook resource names, shared between webhook.yaml and deployment.yaml so the
operator always looks up the exact same names Helm actually rendered.

Only the Service name is capped at 63 chars: unlike Secret, the cert-manager
Certificate/Issuer CRDs, and ValidatingWebhookConfiguration (all validated as a
generic 253-char DNS subdomain), a Kubernetes Service name is validated as a
63-char DNS-1035 label, since it becomes a DNS label in the cluster
(<service>.<namespace>.svc). .fullname is already truncated to 63, but
appending a suffix afterwards can push the Service name back over that limit
for long release names/namespaces, so it is truncated again after
concatenation.
*/}}
{{- define "homeassistant-operator.webhookServiceName" -}}
{{- printf "%s-webhook-service" (include "homeassistant-operator.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "homeassistant-operator.webhookCertSecretName" -}}
{{- printf "%s-webhook-server-cert" (include "homeassistant-operator.fullname" .) }}
{{- end }}

{{- define "homeassistant-operator.webhookCertificateName" -}}
{{- printf "%s-webhook-serving-cert" (include "homeassistant-operator.fullname" .) }}
{{- end }}

{{- define "homeassistant-operator.validatingWebhookConfigurationName" -}}
{{- printf "%s-validating-webhook-configuration" (include "homeassistant-operator.fullname" .) }}
{{- end }}

{{- define "homeassistant-operator.metricsServiceName" -}}
{{- printf "%s-metrics-service" (include "homeassistant-operator.fullname" . | trunc 47 | trimSuffix "-") }}
{{- end }}

{{- define "homeassistant-operator.metricsCertSecretName" -}}
{{- if .Values.metrics.tls.secretName }}
{{- .Values.metrics.tls.secretName }}
{{- else }}
{{- printf "%s-metrics-server-cert" (include "homeassistant-operator.fullname" .) }}
{{- end }}
{{- end }}

{{- define "homeassistant-operator.metricsCertificateName" -}}
{{- printf "%s-metrics-serving-cert" (include "homeassistant-operator.fullname" .) }}
{{- end }}

{{- define "homeassistant-operator.metricsIssuerName" -}}
{{- printf "%s-metrics-selfsigned-issuer" (include "homeassistant-operator.fullname" .) }}
{{- end }}

{{/*
Validate webhook and metrics listener ports in one place so every template
fails with the same message before rendering a Deployment that cannot start.
*/}}
{{- define "homeassistant-operator.validatePorts" -}}
{{- $webhookPort := int .Values.webhook.port -}}
{{- if or (lt $webhookPort 1) (gt $webhookPort 65535) -}}
{{- fail (printf "webhook.port must be between 1 and 65535, got %v" .Values.webhook.port) -}}
{{- end -}}
{{- if .Values.webhook.enabled -}}
{{- if eq $webhookPort 8081 -}}
{{- fail "webhook.port conflicts with the fixed health probe port 8081" -}}
{{- end -}}
{{- $metrics := .Values.metrics | default dict -}}
{{- if $metrics.enabled -}}
{{- $bindAddress := printf "%v" ($metrics.bindAddress | default "") -}}
{{- if ne $bindAddress "0" -}}
{{- if not (contains ":" $bindAddress) -}}
{{- fail (printf "metrics.bindAddress must use host:port form or 0, got %q" $bindAddress) -}}
{{- end -}}
{{- $bindPortText := last (splitList ":" $bindAddress) -}}
{{- if not (regexMatch "^[0-9]+$" $bindPortText) -}}
{{- fail (printf "metrics.bindAddress must end with a numeric port, got %q" $bindAddress) -}}
{{- end -}}
{{- $bindPort := int $bindPortText -}}
{{- if or (lt $bindPort 1) (gt $bindPort 65535) -}}
{{- fail (printf "metrics.bindAddress port must be between 1 and 65535, got %v" $bindPort) -}}
{{- end -}}
{{- if eq $webhookPort $bindPort -}}
{{- fail (printf "webhook.port %d conflicts with metrics.bindAddress port %d" $webhookPort $bindPort) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Reject HA settings that demonstrably conflict with the required per-release
hostname anti-affinity. Unknown namespaceSelector labels and unsupported
matchExpressions operators are left to the scheduler instead of guessing.
*/}}
{{- define "homeassistant-operator.validateHighAvailability" -}}
{{- $ha := .Values.highAvailability | default dict -}}
{{- if $ha.enabled }}
{{- if ne (int .Values.replicaCount) 3 }}
{{- fail (printf "highAvailability.enabled requires replicaCount=3, got %v" .Values.replicaCount) }}
{{- end }}
{{- $releaseNamespace := .Release.Namespace }}
{{- $haLabels := dict "app.kubernetes.io/name" (include "homeassistant-operator.name" .) "app.kubernetes.io/instance" .Release.Name "control-plane" "controller-manager" }}
{{- $podAffinity := index (.Values.affinity | default dict) "podAffinity" | default dict }}
{{- range $term := index $podAffinity "requiredDuringSchedulingIgnoredDuringExecution" | default list }}
{{- $selectorValue := index $term "labelSelector" }}
{{- $hasSelector := and (hasKey $term "labelSelector") (not (kindIs "invalid" $selectorValue)) }}
{{- $selectsOperator := false }}
{{- if $hasSelector }}
{{- $selector := $selectorValue | default dict }}
{{- $matchLabels := index $selector "matchLabels" | default dict }}
{{- $matchExpressions := index $selector "matchExpressions" | default list }}
{{- $candidate := true }}
{{- range $key, $value := $matchLabels }}
{{- if or (not (hasKey $haLabels $key)) (ne (index $haLabels $key) $value) }}
{{- $candidate = false }}
{{- end }}
{{- end }}
{{- range $expr := $matchExpressions }}
{{- $key := index $expr "key" | default "" }}
{{- $op := index $expr "operator" | default "" }}
{{- $values := index $expr "values" | default list }}
{{- if eq $op "In" }}
{{- if or (not (hasKey $haLabels $key)) (not (has (index $haLabels $key) $values)) }}
{{- $candidate = false }}
{{- end }}
{{- else if eq $op "NotIn" }}
{{- if and (hasKey $haLabels $key) (has (index $haLabels $key) $values) }}
{{- $candidate = false }}
{{- end }}
{{- else if eq $op "Exists" }}
{{- if not (hasKey $haLabels $key) }}
{{- $candidate = false }}
{{- end }}
{{- else if eq $op "DoesNotExist" }}
{{- if hasKey $haLabels $key }}
{{- $candidate = false }}
{{- end }}
{{- else }}
{{- $candidate = false }}
{{- end }}
{{- end }}
{{- $selectsOperator = $candidate }}
{{- end }}
{{- $namespaces := index $term "namespaces" | default list }}
{{- $nsSelectorValue := index $term "namespaceSelector" }}
{{- $hasNSSelector := and (hasKey $term "namespaceSelector") (not (kindIs "invalid" $nsSelectorValue)) }}
{{- $scopeIncludesRelease := false }}
{{- if gt (len $namespaces) 0 }}
{{- if has $releaseNamespace $namespaces }}
{{- $scopeIncludesRelease = true }}
{{- end }}
{{- else if not $hasNSSelector }}
{{- $scopeIncludesRelease = true }}
{{- end }}
{{- if $hasNSSelector }}
{{- $nsSelector := $nsSelectorValue | default dict }}
{{- $nsLabels := index $nsSelector "matchLabels" | default dict }}
{{- $nsExpressions := index $nsSelector "matchExpressions" | default list }}
{{- $nsCandidate := true }}
{{- $nsDefinite := true }}
{{- range $key, $value := $nsLabels }}
{{- if eq $key "kubernetes.io/metadata.name" }}
{{- if ne $value $releaseNamespace }}
{{- $nsCandidate = false }}
{{- end }}
{{- else }}
{{- $nsDefinite = false }}
{{- end }}
{{- end }}
{{- range $expr := $nsExpressions }}
{{- if eq (index $expr "key" | default "") "kubernetes.io/metadata.name" }}
{{- $op := index $expr "operator" | default "" }}
{{- $values := index $expr "values" | default list }}
{{- if eq $op "In" }}
{{- if not (has $releaseNamespace $values) }}
{{- $nsCandidate = false }}
{{- end }}
{{- else if eq $op "NotIn" }}
{{- if has $releaseNamespace $values }}
{{- $nsCandidate = false }}
{{- end }}
{{- else if eq $op "DoesNotExist" }}
{{- $nsCandidate = false }}
{{- else if ne $op "Exists" }}
{{- $nsCandidate = false }}
{{- end }}
{{- else }}
{{- $nsDefinite = false }}
{{- end }}
{{- end }}
{{- if and $nsCandidate $nsDefinite }}
{{- $scopeIncludesRelease = true }}
{{- end }}
{{- end }}
{{- if and (eq (index $term "topologyKey" | default "") "kubernetes.io/hostname") $selectsOperator $scopeIncludesRelease }}
{{- fail "highAvailability.enabled conflicts with a required podAffinity term on kubernetes.io/hostname; each replica must run on a different node" }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
