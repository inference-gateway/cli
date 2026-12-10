package domain

import "time"

const (
	todoStatusInProgress = "in_progress"
	todoStatusCompleted  = "completed"
)

// StampTodos returns next with the times of a session's todo list: each item
// keeps what previous recorded for its id, and a status that changed is
// stamped at now. The times of next itself are ignored, so only the session
// decides them.
func StampTodos(previous, next []TodoItem, now time.Time) []TodoItem {
	recorded := make(map[string]TodoItem, len(previous))
	for _, item := range previous {
		recorded[item.ID] = item
	}
	stamped := make([]TodoItem, len(next))
	for i, item := range next {
		stamped[i] = item.stampedAfter(recorded[item.ID], now)
	}
	return stamped
}

// stampedAfter is the item with the times it has once it follows before, the
// same item as the session last saw it, or the zero item when it is new.
func (t TodoItem) stampedAfter(before TodoItem, now time.Time) TodoItem {
	t.StartedAt, t.CompletedAt, t.ElapsedMs = nil, before.CompletedAt, before.ElapsedAt(now).Milliseconds()
	if t.Status == todoStatusInProgress {
		t.ElapsedMs = before.ElapsedMs
		t.StartedAt = before.StartedAt
		if t.StartedAt == nil {
			t.StartedAt = &now
		}
	}
	switch {
	case t.Status != todoStatusCompleted:
		t.CompletedAt = nil
	case t.CompletedAt == nil:
		t.CompletedAt = &now
	}
	return t
}

// PauseTodos closes the stretch the in-progress item is in, since an agent
// waiting on the user is not working on it. The item stays in progress and
// starts a new stretch at ResumeTodos or at the next TodoWrite. The second
// value reports whether an item changed.
func PauseTodos(todos []TodoItem, now time.Time) ([]TodoItem, bool) {
	return eachRunning(todos, func(item TodoItem) TodoItem {
		item.ElapsedMs = item.ElapsedAt(now).Milliseconds()
		item.StartedAt = nil
		return item
	}, TodoItem.Running)
}

// ResumeTodos starts a new stretch for the in-progress item PauseTodos
// stopped, once the user answered. The second value reports whether an item
// changed.
func ResumeTodos(todos []TodoItem, now time.Time) ([]TodoItem, bool) {
	return eachRunning(todos, func(item TodoItem) TodoItem {
		item.StartedAt = &now
		return item
	}, TodoItem.paused)
}

func eachRunning(todos []TodoItem, change func(TodoItem) TodoItem, matches func(TodoItem) bool) ([]TodoItem, bool) {
	changed := false
	out := make([]TodoItem, len(todos))
	for i, item := range todos {
		if matches(item) {
			item = change(item)
			changed = true
		}
		out[i] = item
	}
	return out, changed
}

// Running reports whether the item is in progress and its clock is running,
// which a paused item is not.
func (t TodoItem) Running() bool {
	return t.Status == todoStatusInProgress && t.StartedAt != nil
}

func (t TodoItem) paused() bool {
	return t.Status == todoStatusInProgress && t.StartedAt == nil
}

// ElapsedAt is the time the item has spent in progress by now, the stretch it
// is in progress for included.
func (t TodoItem) ElapsedAt(now time.Time) time.Duration {
	elapsed := time.Duration(t.ElapsedMs) * time.Millisecond
	if t.StartedAt != nil && now.After(*t.StartedAt) {
		elapsed += now.Sub(*t.StartedAt)
	}
	return elapsed
}
