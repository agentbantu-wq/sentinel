package schedule

import (
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestOnCallAtWeeklyRotation(t *testing.T) {
	sched := &model.Schedule{
		ID:       "sched-1",
		Name:     "Primary",
		Timezone: "UTC",
		Rotations: []model.Rotation{{
			Name:         "weekly",
			Type:         model.RotationWeekly,
			Participants: []string{"alice", "bob", "carol"},
			Start:        mustTime("2026-12-07T00:00:00Z"), // a Monday
			ShiftHours:   168,                              // 1 week
		}},
	}
	cases := []struct {
		at   string
		want string
	}{
		{"2026-12-07T12:00:00Z", "alice"}, // week 1
		{"2026-12-13T23:59:00Z", "alice"}, // still week 1
		{"2026-12-14T00:00:00Z", "bob"},   // week 2
		{"2026-12-21T00:00:00Z", "carol"}, // week 3
		{"2026-12-28T00:00:00Z", "alice"}, // wraps around
		{"2026-12-06T12:00:00Z", ""},      // before rotation starts
	}
	for _, c := range cases {
		if got := OnCallAt(sched, nil, mustTime(c.at)); got != c.want {
			t.Errorf("OnCallAt(%s) = %q, want %q", c.at, got, c.want)
		}
	}
}

func TestOnCallAtDailyRotation(t *testing.T) {
	sched := &model.Schedule{
		ID:       "sched-1",
		Name:     "Daily",
		Timezone: "UTC",
		Rotations: []model.Rotation{{
			Name:         "daily",
			Type:         model.RotationDaily,
			Participants: []string{"alice", "bob"},
			Start:        mustTime("2026-12-07T09:00:00Z"),
			ShiftHours:   24,
		}},
	}
	if got := OnCallAt(sched, nil, mustTime("2026-12-07T09:00:00Z")); got != "alice" {
		t.Errorf("day 1 = %q, want alice", got)
	}
	if got := OnCallAt(sched, nil, mustTime("2026-12-08T08:59:00Z")); got != "alice" {
		t.Errorf("just before handoff = %q, want alice", got)
	}
	if got := OnCallAt(sched, nil, mustTime("2026-12-08T09:00:00Z")); got != "bob" {
		t.Errorf("day 2 = %q, want bob", got)
	}
}

func TestOnCallAtOverrideWins(t *testing.T) {
	sched := &model.Schedule{
		ID:       "sched-1",
		Name:     "Primary",
		Timezone: "UTC",
		Rotations: []model.Rotation{{
			Name:         "weekly",
			Type:         model.RotationWeekly,
			Participants: []string{"alice", "bob"},
			Start:        mustTime("2026-12-07T00:00:00Z"),
			ShiftHours:   168,
		}},
	}
	overrides := []*model.Override{{
		ScheduleID: "sched-1",
		UserID:     "dave",
		Start:      mustTime("2026-12-08T00:00:00Z"),
		End:        mustTime("2026-12-10T00:00:00Z"),
	}}
	if got := OnCallAt(sched, overrides, mustTime("2026-12-09T12:00:00Z")); got != "dave" {
		t.Errorf("during override = %q, want dave", got)
	}
	if got := OnCallAt(sched, overrides, mustTime("2026-12-10T00:00:00Z")); got != "alice" {
		t.Errorf("at override end (exclusive) = %q, want alice", got)
	}
	if got := OnCallAt(sched, overrides, mustTime("2026-12-07T12:00:00Z")); got != "alice" {
		t.Errorf("before override = %q, want alice", got)
	}
}

func TestOnCallAtEmptySchedule(t *testing.T) {
	sched := &model.Schedule{ID: "sched-1", Name: "Empty", Timezone: "UTC"}
	if got := OnCallAt(sched, nil, time.Now()); got != "" {
		t.Errorf("empty schedule = %q, want empty", got)
	}
}

func TestNextHandoff(t *testing.T) {
	sched := &model.Schedule{
		ID:       "sched-1",
		Name:     "Daily",
		Timezone: "UTC",
		Rotations: []model.Rotation{{
			Name:         "daily",
			Type:         model.RotationDaily,
			Participants: []string{"alice", "bob"},
			Start:        mustTime("2026-12-07T09:00:00Z"),
			ShiftHours:   24,
		}},
	}
	got := NextHandoff(sched, nil, mustTime("2026-12-07T12:00:00Z"))
	if !got.Equal(mustTime("2026-12-08T09:00:00Z")) {
		t.Errorf("next handoff = %v, want 2026-12-08T09:00:00Z", got)
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(&model.Schedule{Name: "x", Timezone: "America/Chicago", Rotations: []model.Rotation{{Name: "r", Type: model.RotationWeekly, Participants: []string{"a"}, ShiftHours: 168}}}); err != nil {
		t.Errorf("valid schedule rejected: %v", err)
	}
	if err := Validate(&model.Schedule{Name: "x", Timezone: "Mars/Olympus", Rotations: nil}); err == nil {
		t.Errorf("bad timezone accepted")
	}
	if err := Validate(&model.Schedule{Name: "x", Timezone: "UTC", Rotations: []model.Rotation{{Name: "r", Type: model.RotationWeekly, Participants: nil, ShiftHours: 168}}}); err == nil {
		t.Errorf("rotation without participants accepted")
	}
	if err := Validate(&model.Schedule{Name: "x", Timezone: "UTC", Rotations: []model.Rotation{{Name: "r", Type: model.RotationWeekly, Participants: []string{"a"}, ShiftHours: 0}}}); err == nil {
		t.Errorf("rotation with zero shift accepted")
	}
}
