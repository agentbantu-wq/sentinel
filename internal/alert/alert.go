// Package alert normalizes, fingerprints and deduplicates incoming
// monitoring signals, and parses the two M1 ingestion formats: the generic
// webhook and the Prometheus Alertmanager webhook. Datadog, Grafana,
// Splunk and the rest are Milestone 2 — the IngestRequest shape is the
// same for all of them, so adding a parser never changes the pipeline.
//
// Fingerprinting is deterministic: same service + same normalized title +
// same sorted labels = same fingerprint = same incident while the dedup
// window holds. This is how alert storms collapse into one page.
package alert

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// DedupWindow is how long a repeat of the same fingerprint is folded into
// the existing incident instead of paging again.
const DedupWindow = 10 * time.Minute

// IngestRequest is the normalized form every parser produces.
type IngestRequest struct {
	ServiceID string
	Title     string
	Summary   string
	Severity  string
	Source    string
	Labels    map[string]string
}

// NormalizeSeverity maps free-form severities to the three Sentinel values.
func NormalizeSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical", "crit", "page", "p1", "sev1", "sev-1":
		return model.SeverityCritical
	case "info", "information", "low", "p3", "p4":
		return model.SeverityInfo
	case "", "warning", "warn", "major", "p2", "sev2", "sev-2":
		return model.SeverityWarning
	default:
		return model.SeverityWarning
	}
}

// Fingerprint returns the stable dedup key for an alert.
func Fingerprint(serviceID, title string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		// Internal bookkeeping labels (e.g. __sentinel_resolved) are not
		// part of the signal's identity: a resolved Alertmanager alert
		// must hash to the same fingerprint as its firing twin, or
		// auto-resolve can never find the open alert.
		if strings.HasPrefix(k, "__sentinel_") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString(serviceID)
	sb.WriteString("|")
	sb.WriteString(strings.ToLower(strings.TrimSpace(title)))
	for _, k := range keys {
		sb.WriteString("|")
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(labels[k])
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

// GenericWebhook is the payload Sentinel accepts at /ingest/generic.
type GenericWebhook struct {
	Service  string            `json:"service"`
	Title    string            `json:"title"`
	Summary  string            `json:"summary"`
	Severity string            `json:"severity"`
	Source   string            `json:"source"`
	Labels   map[string]string `json:"labels"`
}

// ParseGeneric validates and normalizes a generic webhook payload.
func ParseGeneric(g GenericWebhook) (IngestRequest, error) {
	if strings.TrimSpace(g.Title) == "" {
		return IngestRequest{}, fmt.Errorf("title is required")
	}
	labels := g.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	return IngestRequest{
		Title:    strings.TrimSpace(g.Title),
		Summary:  strings.TrimSpace(g.Summary),
		Severity: NormalizeSeverity(g.Severity),
		Source:   firstNonEmpty(g.Source, "generic-webhook"),
		Labels:   labels,
	}, nil
}

// AlertmanagerPayload is the subset of the Alertmanager webhook format
// Sentinel understands. See
// https://prometheus.io/docs/alerting/latest/configuration/#webhook_config
// It carries the fields a real Alertmanager sends; unknown fields are
// tolerated at decode time (see decodeJSONLenient), so future
// Alertmanager additions do not break ingestion.
type AlertmanagerPayload struct {
	Receiver string `json:"receiver"`
	Status   string `json:"status"`
	Alerts   []struct {
		Status       string            `json:"status"`
		Labels       map[string]string `json:"labels"`
		Annotations  map[string]string `json:"annotations"`
		StartsAt     time.Time         `json:"startsAt"`
		EndsAt       time.Time         `json:"endsAt"`
		GeneratorURL string            `json:"generatorURL"`
		Fingerprint  string            `json:"fingerprint"`
	} `json:"alerts"`
	GroupLabels       map[string]string `json:"groupLabels"`
	CommonLabels      map[string]string `json:"commonLabels"`
	CommonAnnotations map[string]string `json:"commonAnnotations"`
	ExternalURL       string            `json:"externalURL"`
	Version           string            `json:"version"`
	GroupKey          string            `json:"groupKey"`
	TruncatedAlerts   int               `json:"truncatedAlerts"`
}

// ParseAlertmanager converts each alert in an Alertmanager webhook into
// an IngestRequest. Alerts with status "resolved" are returned with
// Severity preserved and a Resolved flag via the Labels map entry
// "__sentinel_resolved" — the service layer resolves matching incidents.
func ParseAlertmanager(p AlertmanagerPayload) ([]IngestRequest, error) {
	if len(p.Alerts) == 0 {
		return nil, fmt.Errorf("alertmanager payload has no alerts")
	}
	out := make([]IngestRequest, 0, len(p.Alerts))
	for _, a := range p.Alerts {
		title := a.Labels["alertname"]
		if title == "" {
			title = "Unnamed alert"
		}
		summary := a.Annotations["summary"]
		if summary == "" {
			summary = a.Annotations["description"]
		}
		labels := map[string]string{}
		for k, v := range a.Labels {
			labels[k] = v
		}
		if a.Status == "resolved" {
			labels["__sentinel_resolved"] = "true"
		}
		out = append(out, IngestRequest{
			Title:    title,
			Summary:  summary,
			Severity: NormalizeSeverity(a.Labels["severity"]),
			Source:   "alertmanager",
			Labels:   labels,
		})
	}
	return out, nil
}

// ShouldDedup reports whether an existing firing alert should absorb a
// repeat: same fingerprint and the last sighting is inside the window.
func ShouldDedup(existing *model.Alert, now time.Time) bool {
	if existing == nil || existing.Status != "firing" {
		return false
	}
	return !now.After(existing.LastSeenAt.Add(DedupWindow))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
