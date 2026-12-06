// Package schedule answers one question deterministically: who is on call
// right now? No AI, no heuristics, no network calls — pure time math over
// a Schedule's rotations plus its overrides. This is the foundation of
// ADR-0002 (deterministic paging): if this function is wrong, someone
// doesn't get paged, so it is covered by table-driven tests.
package schedule

import (
	"fmt"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// OnCallAt returns the user ID on call for sched at time t, or "" if no
// one is scheduled. Rules, in precedence order:
//
//  1. An override covering t wins over everything.
//  2. Otherwise the first rotation (in schedule order) with a participant
//     at t wins. Rotations are evaluated independently; a schedule with a
//     primary and a secondary rotation returns the primary's user — the
//     secondary is a separate schedule target in escalation policies.
//
// Rotation math: shifts are consecutive ShiftHours-long blocks starting at
// Rotation.Start; participant index = floor(elapsed/shift) mod len(participants).
func OnCallAt(sched *model.Schedule, overrides []*model.Override, t time.Time) string {
	for _, o := range overrides {
		if o.ScheduleID == sched.ID && !t.Before(o.Start) && t.Before(o.End) {
			return o.UserID
		}
	}
	for _, rot := range sched.Rotations {
		if len(rot.Participants) == 0 || rot.ShiftHours <= 0 {
			continue
		}
		if t.Before(rot.Start) {
			continue
		}
		elapsed := t.Sub(rot.Start)
		shift := time.Duration(rot.ShiftHours) * time.Hour
		index := int(elapsed/shift) % len(rot.Participants)
		return rot.Participants[index]
	}
	return ""
}

// OnCallNow is OnCallAt for the current time.
func OnCallNow(sched *model.Schedule, overrides []*model.Override) string {
	return OnCallAt(sched, overrides, time.Now().UTC())
}

// NextHandoff returns when the current on-call user changes, or the zero
// time if nobody is on call. Useful for the UI and for pre-computing
// notifications.
func NextHandoff(sched *model.Schedule, overrides []*model.Override, t time.Time) time.Time {
	// An active override ends the current assignment at its End.
	for _, o := range overrides {
		if o.ScheduleID == sched.ID && !t.Before(o.Start) && t.Before(o.End) {
			return o.End
		}
	}
	for _, rot := range sched.Rotations {
		if len(rot.Participants) == 0 || rot.ShiftHours <= 0 || t.Before(rot.Start) {
			continue
		}
		shift := time.Duration(rot.ShiftHours) * time.Hour
		elapsed := t.Sub(rot.Start)
		current := int(elapsed / shift)
		return rot.Start.Add(time.Duration(current+1) * shift)
	}
	return time.Time{}
}

// Validate checks a schedule for configuration errors before it is stored.
func Validate(sched *model.Schedule) error {
	if sched.Name == "" {
		return fmt.Errorf("schedule name is required")
	}
	if _, err := time.LoadLocation(sched.Timezone); err != nil {
		return fmt.Errorf("invalid timezone %q: %w", sched.Timezone, err)
	}
	for _, rot := range sched.Rotations {
		if len(rot.Participants) == 0 {
			return fmt.Errorf("rotation %q has no participants", rot.Name)
		}
		if rot.ShiftHours <= 0 {
			return fmt.Errorf("rotation %q must have shift_hours > 0", rot.Name)
		}
		switch rot.Type {
		case model.RotationWeekly, model.RotationDaily, model.RotationHourly:
		default:
			return fmt.Errorf("rotation %q has unknown type %q", rot.Name, rot.Type)
		}
	}
	return nil
}
