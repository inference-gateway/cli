package computer

import (
	"context"
	"testing"

	computermocks "github.com/inference-gateway/cli/tests/mocks/computer"

	config "github.com/inference-gateway/cli/config"
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
)

func TestScreenControlTakeOverClearsTheCues(t *testing.T) {
	cues := &computermocks.FakeScreenCues{}
	control := NewScreenControl(config.DefaultConfig(), nil, cues)
	if err := control.TakeOver(); err != nil {
		t.Fatalf("take over: %v", err)
	}
	control.HandBack()
	if got := cues.ClearCallCount(); got != 1 {
		t.Fatalf("cleared %d times, want once on take-over", got)
	}
}

func TestExecutorCuesEachInputAction(t *testing.T) {
	tests := []struct {
		name        string
		action      computerdomain.Action
		x, y        int
		wantPointer bool
		wantKeys    string
	}{
		{name: "a click at its screen target", action: computerdomain.Action{Kind: computerdomain.ActionClick}, x: 640, y: 400, wantPointer: true},
		{name: "a move", action: computerdomain.Action{Kind: computerdomain.ActionMove}, x: 12, y: 34, wantPointer: true},
		{name: "typed text", action: computerdomain.Action{Kind: computerdomain.ActionType, Text: "hello"}, wantKeys: "hello"},
		{name: "a key combo", action: computerdomain.Action{Kind: computerdomain.ActionKey, Combo: "ctrl+l"}, wantKeys: "ctrl+l"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cues := &computermocks.FakeScreenCues{}
			executor := newExecutor(config.DefaultConfig(), nil, nil, nil, cues)
			executor.publishInput(context.Background(), tt.action, 1280, 800)(tt.action.Kind, tt.x, tt.y)
			if !tt.wantPointer {
				if cues.KeysCallCount() != 1 || cues.KeysArgsForCall(0) != tt.wantKeys || cues.PointerCallCount() != 0 {
					t.Fatalf("keys cued %d times, want %q once and no pointer", cues.KeysCallCount(), tt.wantKeys)
				}
				return
			}
			if cues.PointerCallCount() != 1 || cues.KeysCallCount() != 0 {
				t.Fatalf("pointer cued %d times, keys %d, want the pointer once", cues.PointerCallCount(), cues.KeysCallCount())
			}
			if kind, x, y := cues.PointerArgsForCall(0); kind != tt.action.Kind || x != tt.x || y != tt.y {
				t.Fatalf("pointer cued as %s at (%d, %d), want %s at (%d, %d)", kind, x, y, tt.action.Kind, tt.x, tt.y)
			}
		})
	}
}

func TestExecutorCuesDrivingUnlessThePersonHoldsTheScreen(t *testing.T) {
	held := &computermocks.FakeScreenControl{}
	held.HeldReturns(true)
	tests := []struct {
		name   string
		screen computerdomain.ScreenControl
		want   int
	}{
		{name: "no screen control", screen: nil, want: 1},
		{name: "the agent drives", screen: &computermocks.FakeScreenControl{}, want: 1},
		{name: "the person holds it", screen: held, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cues := &computermocks.FakeScreenCues{}
			newExecutor(config.DefaultConfig(), nil, nil, tt.screen, cues).cueDriving()
			if got := cues.DrivingCallCount(); got != tt.want {
				t.Fatalf("driving cued %d times, want %d", got, tt.want)
			}
		})
	}
}
