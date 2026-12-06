// Package incident is the lifecycle state machine for incidents.
//
// Transitions are the only way an incident changes status, and every
// transition is explicit, validated and auditable:
//
//	triggered -> acknowledged -> resolved
//	triggered -> resolved (resolve without ack is allowed; the ack is
//	recorded as skipped in the audit log by the service layer)
//
// There is no transition back to triggered, and no deletion.
package incident

import (
	"fmt"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// Acknowledge moves a triggered incident to acknowledged. It is an error
// to acknowledge anything else.
func Acknowledge(inc *model.Incident, userID string, now time.Time) error {
	if inc.Status != model.IncidentTriggered {
		return fmt.Errorf("cannot acknowledge incident in status %q", inc.Status)
	}
	inc.Status = model.IncidentAcknowledged
	inc.AckedAt = &now
	inc.AckedBy = userID
	inc.AssignedUserID = userID
	inc.NextEscalationAt = nil // ack stops all further escalation
	return nil
}

// Resolve moves a triggered or acknowledged incident to resolved.
func Resolve(inc *model.Incident, userID string, now time.Time) error {
	if inc.Status == model.IncidentResolved {
		return fmt.Errorf("incident is already resolved")
	}
	inc.Status = model.IncidentResolved
	inc.ResolvedAt = &now
	inc.ResolvedBy = userID
	inc.NextEscalationAt = nil
	return nil
}

// TimeToAck returns how long the incident waited for acknowledgement, or
// zero if it was never acknowledged.
func TimeToAck(inc *model.Incident) time.Duration {
	if inc.AckedAt == nil {
		return 0
	}
	return inc.AckedAt.Sub(inc.CreatedAt)
}

// TimeToResolve returns how long the incident lived, or zero if unresolved.
func TimeToResolve(inc *model.Incident) time.Duration {
	if inc.ResolvedAt == nil {
		return 0
	}
	return inc.ResolvedAt.Sub(inc.CreatedAt)
}
