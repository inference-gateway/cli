package domain

import (
	"testing"
	"time"
)

func TestStampTodos(t *testing.T) {
	start := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	ptr := func(minutes int) *time.Time { stamp := at(minutes); return &stamp }
	const minute = int64(time.Minute / time.Millisecond)

	tests := []struct {
		name     string
		previous []TodoItem
		next     []TodoItem
		now      time.Time
		want     TodoItem
	}{
		{
			name: "a new pending item has no times",
			next: []TodoItem{{ID: "1", Status: "pending"}},
			now:  at(0),
			want: TodoItem{ID: "1", Status: "pending"},
		},
		{
			name: "an item that starts is stamped",
			next: []TodoItem{{ID: "1", Status: "in_progress"}},
			now:  at(1),
			want: TodoItem{ID: "1", Status: "in_progress", StartedAt: ptr(1)},
		},
		{
			name:     "an item still in progress keeps its start",
			previous: []TodoItem{{ID: "1", Status: "in_progress", StartedAt: ptr(1)}},
			next:     []TodoItem{{ID: "1", Status: "in_progress"}},
			now:      at(3),
			want:     TodoItem{ID: "1", Status: "in_progress", StartedAt: ptr(1)},
		},
		{
			name:     "an item that completes adds up its stretch",
			previous: []TodoItem{{ID: "1", Status: "in_progress", StartedAt: ptr(1)}},
			next:     []TodoItem{{ID: "1", Status: "completed"}},
			now:      at(5),
			want:     TodoItem{ID: "1", Status: "completed", CompletedAt: ptr(5), ElapsedMs: 4 * minute},
		},
		{
			name:     "a completed item keeps its times",
			previous: []TodoItem{{ID: "1", Status: "completed", CompletedAt: ptr(5), ElapsedMs: 4 * minute}},
			next:     []TodoItem{{ID: "1", Status: "completed"}},
			now:      at(9),
			want:     TodoItem{ID: "1", Status: "completed", CompletedAt: ptr(5), ElapsedMs: 4 * minute},
		},
		{
			name:     "an item put back to pending keeps the time it took",
			previous: []TodoItem{{ID: "1", Status: "in_progress", StartedAt: ptr(1)}},
			next:     []TodoItem{{ID: "1", Status: "pending"}},
			now:      at(3),
			want:     TodoItem{ID: "1", Status: "pending", ElapsedMs: 2 * minute},
		},
		{
			name:     "an item started again adds to the time it took",
			previous: []TodoItem{{ID: "1", Status: "pending", ElapsedMs: 2 * minute}},
			next:     []TodoItem{{ID: "1", Status: "in_progress"}},
			now:      at(6),
			want:     TodoItem{ID: "1", Status: "in_progress", StartedAt: ptr(6), ElapsedMs: 2 * minute},
		},
		{
			name:     "a completed item that is reopened is no longer completed",
			previous: []TodoItem{{ID: "1", Status: "completed", CompletedAt: ptr(5), ElapsedMs: 4 * minute}},
			next:     []TodoItem{{ID: "1", Status: "in_progress"}},
			now:      at(7),
			want:     TodoItem{ID: "1", Status: "in_progress", StartedAt: ptr(7), ElapsedMs: 4 * minute},
		},
		{
			name: "an item completed without ever being in progress took no time",
			next: []TodoItem{{ID: "1", Status: "completed"}},
			now:  at(2),
			want: TodoItem{ID: "1", Status: "completed", CompletedAt: ptr(2)},
		},
		{
			name:     "the times a caller supplies are ignored",
			previous: []TodoItem{{ID: "1", Status: "in_progress", StartedAt: ptr(1)}},
			next:     []TodoItem{{ID: "1", Status: "completed", CompletedAt: ptr(0), ElapsedMs: 99 * minute}},
			now:      at(2),
			want:     TodoItem{ID: "1", Status: "completed", CompletedAt: ptr(2), ElapsedMs: minute},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StampTodos(tt.previous, tt.next, tt.now)[0]
			if got.ID != tt.want.ID || got.Status != tt.want.Status || got.ElapsedMs != tt.want.ElapsedMs ||
				!sameTime(got.StartedAt, tt.want.StartedAt) || !sameTime(got.CompletedAt, tt.want.CompletedAt) {
				t.Errorf("StampTodos() = %+v, want %+v", describe(got), describe(tt.want))
			}
		})
	}
}

func TestPauseAndResumeTodosSkipTheWaitOnTheUser(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	todos := []TodoItem{
		{ID: "1", Status: "completed", ElapsedMs: 5_000},
		{ID: "2", Status: "in_progress", StartedAt: &started, ElapsedMs: 60_000},
		{ID: "3", Status: "pending"},
	}

	paused, changed := PauseTodos(todos, started.Add(30*time.Second))
	if !changed || paused[1].StartedAt != nil || paused[1].ElapsedMs != 90_000 || paused[1].Status != "in_progress" {
		t.Fatalf("PauseTodos() = %+v, changed %v", describe(paused[1]), changed)
	}
	if paused[0].ElapsedMs != 5_000 || paused[2].Status != "pending" {
		t.Fatalf("PauseTodos() touched other items: %+v %+v", describe(paused[0]), describe(paused[2]))
	}
	if _, again := PauseTodos(paused, started.Add(time.Minute)); again {
		t.Fatal("pausing a paused list reports a change")
	}

	answered := started.Add(10 * time.Minute)
	resumed, changed := ResumeTodos(paused, answered)
	if !changed || !sameTime(resumed[1].StartedAt, &answered) || resumed[1].ElapsedMs != 90_000 {
		t.Fatalf("ResumeTodos() = %+v, changed %v", describe(resumed[1]), changed)
	}
	if got, want := resumed[1].ElapsedAt(answered.Add(time.Second)), 91*time.Second; got != want {
		t.Errorf("ElapsedAt() after the wait = %v, want %v", got, want)
	}
	if _, again := ResumeTodos(resumed, answered); again {
		t.Fatal("resuming a running list reports a change")
	}
}

func TestANextTodoWriteResumesAPausedItem(t *testing.T) {
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	previous := []TodoItem{{ID: "1", Status: "in_progress", ElapsedMs: 90_000}}
	got := StampTodos(previous, []TodoItem{{ID: "1", Status: "in_progress"}}, now)[0]
	if !sameTime(got.StartedAt, &now) || got.ElapsedMs != 90_000 {
		t.Errorf("StampTodos() = %+v, want a new stretch from now over 90s", describe(got))
	}
}

func TestTodoItemElapsedAtCountsTheRunningStretch(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	item := TodoItem{Status: "in_progress", StartedAt: &started, ElapsedMs: 60_000}
	if got, want := item.ElapsedAt(started.Add(30*time.Second)), 90*time.Second; got != want {
		t.Errorf("ElapsedAt() = %v, want %v", got, want)
	}
	done := TodoItem{Status: "completed", ElapsedMs: 60_000}
	if got, want := done.ElapsedAt(started.Add(time.Hour)), time.Minute; got != want {
		t.Errorf("ElapsedAt() of a completed item = %v, want %v", got, want)
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func describe(item TodoItem) map[string]any {
	out := map[string]any{"id": item.ID, "status": item.Status, "elapsed_ms": item.ElapsedMs}
	if item.StartedAt != nil {
		out["started_at"] = item.StartedAt.Format(time.RFC3339)
	}
	if item.CompletedAt != nil {
		out["completed_at"] = item.CompletedAt.Format(time.RFC3339)
	}
	return out
}
