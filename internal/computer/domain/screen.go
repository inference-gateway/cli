package domain

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrScreenNotHeld refuses an input for a screen nobody holds, so a stale
// tab cannot drive what it handed back.
var ErrScreenNotHeld = errors.New("the screen is not held")

// ScreenRefusalUnsupportedInput is the stable code beside the refusal of an
// input kind the screen does not drive, so a caller matches the refusal
// without matching its wording.
const ScreenRefusalUnsupportedInput = "unsupported_input"

// UnsupportedInputRefusal refuses the input kind the screen does not drive.
// Its wording stays what older displays match, and its code rides beside it
// for the ones that match the refusal itself.
type UnsupportedInputRefusal struct {
	Kind ActionKind
}

// Error is the message the refusal carries.
func (r UnsupportedInputRefusal) Error() string {
	return fmt.Sprintf("unsupported screen input %q", r.Kind)
}

// Code is the stable code a caller matches the refusal on.
func (r UnsupportedInputRefusal) Code() string {
	return ScreenRefusalUnsupportedInput
}

// screenInputKinds are the kinds a person drives a held screen with: the
// pointer, wheel and keyboard. Observations stay out, and so does the
// accessibility press, which the person's own click replaces.
var screenInputKinds = []ActionKind{
	ActionMove, ActionClick, ActionDoubleClick, ActionMouseDown, ActionMouseUp, ActionScroll, ActionType, ActionKey,
}

// pointerInputKinds are the person's inputs that happen at a place on the screen.
var pointerInputKinds = []ActionKind{ActionMove, ActionClick, ActionDoubleClick, ActionMouseDown, ActionMouseUp}

// IsInputAction reports whether the agent executes the kind by driving the
// pointer, keyboard or clipboard, so it waits while the person holds the
// screen. Observations capture or read and never wait.
func IsInputAction(kind ActionKind) bool {
	switch kind {
	case ActionMove, ActionClick, ActionDoubleClick, ActionTripleClick, ActionScroll, ActionType, ActionKey, ActionPress:
		return true
	}
	return false
}

// ScreenInput is one person-driven input on the session's screen, in the frame
// space the Screen view's image uses. Kind is move, click, double_click,
// mouse_down, mouse_up, scroll, type or key, and the other fields mean what
// they mean on Action.
type ScreenInput struct {
	Kind      ActionKind `json:"kind"`
	X         int        `json:"x,omitempty"`
	Y         int        `json:"y,omitempty"`
	Text      string     `json:"text,omitempty"`
	Combo     string     `json:"combo,omitempty"`
	Button    string     `json:"button,omitempty"`
	Direction string     `json:"direction,omitempty"`
	Amount    int        `json:"amount,omitempty"`
}

// Action builds the action this input drives the screen with, so the display
// dispatch stays one code path with the Computer tool's and validates both.
func (s ScreenInput) Action() (Action, error) {
	if !slices.Contains(screenInputKinds, s.Kind) {
		return Action{}, UnsupportedInputRefusal{Kind: s.Kind}
	}
	a := Action{
		Kind:      s.Kind,
		Text:      s.Text,
		Combo:     s.Combo,
		Button:    s.Button,
		Direction: s.Direction,
		Amount:    s.Amount,
	}
	if slices.Contains(pointerInputKinds, a.Kind) {
		a.Target = &Target{X: s.X, Y: s.Y}
	}
	return a, nil
}

// HeldButtons are the pointer buttons a person pressed and has not let go of,
// so a hold that ends mid-drag can release them.
type HeldButtons map[string]struct{}

// Track follows one performed action: a mouse_down holds its button and a
// mouse_up lets it go. Every other action leaves the buttons as they are.
func (h HeldButtons) Track(a Action) {
	button := cmp.Or(a.Button, "left")
	switch a.Kind {
	case ActionMouseDown:
		h[button] = struct{}{}
	case ActionMouseUp:
		delete(h, button)
	}
}

// Names lists the held buttons in a stable order.
func (h HeldButtons) Names() []string {
	return slices.Sorted(maps.Keys(h))
}

// ScreenFollower keeps the streamed screen current for the person who holds
// it. It is told when a hold starts or ends and when an input has landed.
type ScreenFollower interface {
	HoldChanged(held bool)
	InputLanded()
}

// ScreenControl owns the take-over invariant: exactly one actor, the person at
// the keyboard or the agent, drives a screen at a time. TakeOver claims it for
// the person, HandBack hands it to the agent and WaitRelease blocks one agent
// input action until the person lets go.
type ScreenControl interface {
	// TakeOver claims the screen for the person. It fails while the person
	// already holds it, from another tab of the same session or another one.
	TakeOver() error
	// HandBack releases the screen to the agent and reports whether it was
	// held. Releasing an unheld screen is a no-op.
	HandBack() bool
	// Held reports whether the person currently drives the screen.
	Held() bool
	// WaitRelease blocks while the person drives the screen and returns when
	// the agent may act again, or the context's error when its turn ends.
	WaitRelease(ctx context.Context) error
	// Drive performs one person input on the held screen in frame space,
	// and refuses with ErrScreenNotHeld when nobody holds it.
	Drive(ctx context.Context, input ScreenInput) error
	// Follow names who keeps the streamed screen current during a hold,
	// replacing the follower before it.
	Follow(follower ScreenFollower)
}

// ScreenCues draw on the screen itself what the agent does with it, for a
// person watching the computer: that the agent drives it, where its pointer
// goes and what it clicks, and the keys it types. A take-over clears them, as
// the person drives from then on. Coordinates are in screen space.
type ScreenCues interface {
	Driving()
	Pointer(kind ActionKind, x, y int)
	Keys(text string)
	Clear()
}

// NoScreenCues are the cues of a screen nobody watches: they draw nothing.
type NoScreenCues struct{}

func (NoScreenCues) Driving() {}

func (NoScreenCues) Pointer(ActionKind, int, int) {}

func (NoScreenCues) Keys(string) {}

func (NoScreenCues) Clear() {}
