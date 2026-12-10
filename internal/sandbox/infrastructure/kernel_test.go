package sandboxinfra

import (
	"slices"
	"strings"
	"testing"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

func TestCommand_UnconfinedWhenEnforceIsOff(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Tools.Sandbox.Filesystem.Enforce = false

	child := Command(t.Context(), cfg, agentdomain.AgentModeStandard, "echo hi")

	if want := []string{"bash", "-c", "echo hi"}; !slices.Equal(child.Cmd.Args, want) {
		t.Fatalf("Command args = %q, want %q", child.Cmd.Args, want)
	}
}

func TestDeniedHint(t *testing.T) {
	tests := []struct {
		output string
		mode   agentdomain.AgentMode
		names  string
	}{
		{output: "touch: /Users/x/f: Operation not permitted", mode: agentdomain.AgentModeAutoAccept, names: "sandbox.yaml"},
		{output: "mkdir: cannot create directory '/home/x/f': Permission denied", mode: agentdomain.AgentModeStandard, names: "sandbox.yaml"},
		{output: "mkdir: cannot create directory '/home/x/f': Permission denied", mode: agentdomain.AgentModePlan, names: "plan mode"},
		{output: "exit status 1", mode: agentdomain.AgentModePlan},
	}
	for _, tt := range tests {
		hint := DeniedHint(tt.output, tt.mode)
		if (hint != "") != (tt.names != "") || !strings.Contains(hint, tt.names) {
			t.Errorf("DeniedHint(%q, %s) = %q, want it to name %q", tt.output, tt.mode, hint, tt.names)
		}
	}
	plan := DeniedHint("Permission denied", agentdomain.AgentModePlan)
	if !strings.Contains(plan, "leave plan mode") || strings.Contains(plan, "add the path") {
		t.Errorf("the plan-mode hint must ask for a mode switch, not a path: %q", plan)
	}
}
