// Package storm detects alert storms deterministically: many firing alerts
// from one service inside a short window. No LLM, no heuristics that learn
// — a fixed window and a fixed threshold, so the same input always yields
// the same verdict. A storm is a signal that the paging contract is about
// to be flooded, not a diagnosis.
package storm

import (
	"sort"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// Window is how far back a storm looks; Threshold is how many firing
// alerts from one service inside the window count as a storm.
const (
	Window    = 10 * time.Minute
	Threshold = 5
)

// Storm is one service in storm state.
type Storm struct {
	ServiceID            string    `json:"service_id"`
	AlertCount           int       `json:"alert_count"`
	DistinctFingerprints int       `json:"distinct_fingerprints"`
	MaxSeverity          string    `json:"max_severity"`
	FirstSeenAt          time.Time `json:"first_seen_at"`
	LastSeenAt           time.Time `json:"last_seen_at"`
}

var severityRank = map[string]int{
	model.SeverityInfo: 1, model.SeverityWarning: 2, model.SeverityCritical: 3,
}

// Detect groups firing alerts by service and returns one Storm per service
// with at least Threshold firing alerts seen inside Window ending at now.
// Alerts outside the window or not firing are ignored. Results are sorted
// by alert count, most severe first.
func Detect(alerts []*model.Alert, now time.Time) []Storm {
	byService := map[string][]*model.Alert{}
	for _, a := range alerts {
		if a == nil || a.Status != "firing" {
			continue
		}
		if a.LastSeenAt.Before(now.Add(-Window)) {
			continue
		}
		byService[a.ServiceID] = append(byService[a.ServiceID], a)
	}
	out := []Storm{}
	for svc, list := range byService {
		if len(list) < Threshold {
			continue
		}
		fps := map[string]struct{}{}
		maxSev := model.SeverityInfo
		first := list[0].CreatedAt
		last := list[0].LastSeenAt
		for _, a := range list {
			fps[a.Fingerprint] = struct{}{}
			if severityRank[a.Severity] > severityRank[maxSev] {
				maxSev = a.Severity
			}
			if a.CreatedAt.Before(first) {
				first = a.CreatedAt
			}
			if a.LastSeenAt.After(last) {
				last = a.LastSeenAt
			}
		}
		out = append(out, Storm{
			ServiceID:            svc,
			AlertCount:           len(list),
			DistinctFingerprints: len(fps),
			MaxSeverity:          maxSev,
			FirstSeenAt:          first,
			LastSeenAt:           last,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AlertCount != out[j].AlertCount {
			return out[i].AlertCount > out[j].AlertCount
		}
		return severityRank[out[i].MaxSeverity] > severityRank[out[j].MaxSeverity]
	})
	return out
}
