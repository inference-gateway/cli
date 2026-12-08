package conversation

import (
	"strings"
	"testing"

	convmocks "github.com/inference-gateway/cli/tests/mocks/conversation"
)

func TestPlanExecutionPrompt(t *testing.T) {
	tests := []struct {
		name     string
		planID   string
		contains []string
		absent   string
	}{
		{name: "points at the stored plan", planID: "2026-06-28-090000-plan", contains: []string{"infer plans show 2026-06-28-090000-plan", "fresh session"}},
		{name: "generic without an id", planID: "", contains: []string{"proceed"}, absent: "infer plans show"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PlanExecutionPrompt(tt.planID)
			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("prompt %q lacks %q", got, want)
				}
			}
			if tt.absent != "" && strings.Contains(got, tt.absent) {
				t.Errorf("prompt %q contains %q", got, tt.absent)
			}
		})
	}
}

func TestStartPlanExecutionOpensAFreshSessionWithAHiddenPrompt(t *testing.T) {
	repo := &convmocks.FakeConversationRepository{}

	if err := StartPlanExecution(repo, "plan-1"); err != nil {
		t.Fatalf("StartPlanExecution: %v", err)
	}
	if repo.ContinueConversationCallCount() != 1 {
		t.Fatalf("continued conversations = %d, want one continued from the planning one", repo.ContinueConversationCallCount())
	}
	if repo.AddMessageCallCount() != 1 || !repo.AddMessageArgsForCall(0).Hidden {
		t.Fatalf("messages added = %d, want one hidden plan prompt", repo.AddMessageCallCount())
	}
}
