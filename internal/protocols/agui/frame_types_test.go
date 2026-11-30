package agui

import "testing"

func TestEventTypesSpellTheWire(t *testing.T) {
	spelled := map[string]string{
		EventTypeRunStarted:         "RUN_STARTED",
		EventTypeRunFinished:        "RUN_FINISHED",
		EventTypeRunError:           "RUN_ERROR",
		EventTypeCustom:             "CUSTOM",
		EventTypeMessagesSnapshot:   "MESSAGES_SNAPSHOT",
		EventTypeTextMessageContent: "TEXT_MESSAGE_CONTENT",
	}
	for got, want := range spelled {
		if got != want {
			t.Errorf("%q drifted from the wire, which spells %q", got, want)
		}
	}
}

func TestFrameTypeReadsTheDeclaredType(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		want  string
	}{
		{"a run event", `{"type":"RUN_STARTED","threadId":"t","runId":"r"}`, EventTypeRunStarted},
		{"a snapshot", `{"type":"MESSAGES_SNAPSHOT","messages":[]}`, EventTypeMessagesSnapshot},
		{"an app frame", `{"type":"run_agent_input"}`, "run_agent_input"},
		{"no type", `{}`, ""},
		{"undecodable", `{`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FrameType([]byte(tt.frame)); got != tt.want {
				t.Fatalf("FrameType(%s) = %q, want %q", tt.frame, got, tt.want)
			}
		})
	}
}
