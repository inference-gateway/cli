package computer

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
	accessibility "github.com/inference-gateway/cli/internal/computer/infrastructure/accessibility"
	display "github.com/inference-gateway/cli/internal/computer/infrastructure/display"
)

const maxTypeTextLength = 10000

const maxJPEGQuality = 100

// Executor performs computer-use actions through the display controller.
// Action and observation coordinates are in the frame coordinate space (the
// space screenshots and their annotations use).
type Executor struct {
	cfg           *config.Config
	accessibility accessibility.Provider
	notifier      agentdomain.UINotifier
	screen        computerdomain.ScreenControl
	cues          computerdomain.ScreenCues
}

// NewExecutor creates an Executor. The screen control, when wired, parks input
// actions while a person holds the screen, and the cues, when wired, draw the
// agent's actions on the screen.
func NewExecutor(cfg *config.Config, notifier agentdomain.UINotifier, screen computerdomain.ScreenControl, cues computerdomain.ScreenCues) *Executor {
	return newExecutor(cfg, accessibility.NewProvider(), notifier, screen, cues)
}

func newExecutor(cfg *config.Config, provider accessibility.Provider, notifier agentdomain.UINotifier, screen computerdomain.ScreenControl, cues computerdomain.ScreenCues) *Executor {
	if notifier == nil {
		notifier = agentdomain.NoopUINotifier{}
	}
	if cues == nil {
		cues = computerdomain.NoScreenCues{}
	}
	return &Executor{cfg: cfg, accessibility: provider, notifier: notifier, screen: screen, cues: cues}
}

// Do executes one action and returns the resulting observation.
func (e *Executor) Do(ctx context.Context, a computerdomain.Action) (*computerdomain.Observation, error) {
	if err := e.awaitScreen(ctx, a.Kind); err != nil {
		return nil, err
	}
	if err := acquireScreenLock(); err != nil {
		return nil, err
	}
	provider, err := display.DetectDisplay()
	if err != nil {
		return nil, err
	}
	controller, err := provider.GetController()
	if err != nil {
		return nil, err
	}
	defer func() { _ = controller.Close() }()

	screenW, screenH, err := controller.GetScreenDimensions(ctx)
	if err != nil {
		return nil, err
	}
	if screenW <= 0 || screenH <= 0 {
		return nil, fmt.Errorf("no usable display (reported %dx%d)", screenW, screenH)
	}
	frameW, frameH := e.cfg.ComputerUse.Screenshot.FitDims(screenW, screenH)
	obs := &computerdomain.Observation{Width: frameW, Height: frameH}
	e.cueDriving()

	switch a.Kind {
	case computerdomain.ActionScreenshot:
		err = e.screenshot(ctx, controller, a.Target, obs, screenW, screenH)
	case computerdomain.ActionAccessibility:
		e.observeAccessibility(ctx, a.Scope, obs, screenW, screenH)
	case computerdomain.ActionCursor:
		var x, y int
		if x, y, err = controller.GetCursorPosition(ctx); err == nil {
			obs.CursorX, obs.CursorY = x*frameW/screenW, y*frameH/screenH
			obs.Message = fmt.Sprintf("cursor at (%d, %d) in the %dx%d frame space", obs.CursorX, obs.CursorY, frameW, frameH)
		}
	case computerdomain.ActionPress:
		e.pressAccessibility(ctx, a.Scope, a.Label, obs)
	case computerdomain.ActionMove, computerdomain.ActionClick, computerdomain.ActionDoubleClick, computerdomain.ActionTripleClick, computerdomain.ActionScroll, computerdomain.ActionType, computerdomain.ActionKey:
		err = inputDispatch(ctx, controller, a, obs, screenW, screenH, e.publishInput(ctx, a, screenW, screenH))
	default:
		return nil, fmt.Errorf("unknown action %q", a.Kind)
	}
	if err != nil {
		return nil, err
	}
	return obs, nil
}

func (e *Executor) observeAccessibility(ctx context.Context, target string, obs *computerdomain.Observation, screenW, screenH int) {
	target = defaultAccessibilityTarget(target)
	elements, err := e.accessibility.Elements(ctx, target)
	if err != nil {
		obs.Message = accessibilityFallback("Accessibility tree unavailable", err)
		return
	}
	if len(elements) == 0 {
		obs.Message = "Accessibility tree returned no useful elements. Use the Computer screenshot action as fallback."
		return
	}
	scaleAccessibilityElements(elements, obs.Width, obs.Height, screenW, screenH)
	obs.Elements = elements
	obs.Message = fmt.Sprintf("accessibility tree for %s: %d elements in the %dx%d frame space, each bbox is [left, top, right, bottom]", target, len(elements), obs.Width, obs.Height)
}

func (e *Executor) pressAccessibility(ctx context.Context, target, label string, obs *computerdomain.Observation) {
	target = defaultAccessibilityTarget(target)
	if err := e.accessibility.Press(ctx, target, label); err != nil {
		obs.Message = e.pressMissMessage(ctx, target, label, err)
		return
	}
	obs.Message = fmt.Sprintf("pressed accessibility element %q in %s without taking a screenshot", label, target)
}

// pressMissMessage explains a failed press. When no element had the exact
// label, it names the pressable labels containing it, so a press of "fzf"
// learns the exact "Select project fzf" instead of falling back to a
// screenshot.
func (e *Executor) pressMissMessage(ctx context.Context, target, label string, err error) string {
	fallback := accessibilityFallback("Nothing was pressed", err)
	if !errors.Is(err, accessibility.ErrElementNotFound) {
		return fallback
	}
	elements, err := e.accessibility.Elements(ctx, target)
	if err != nil {
		return fallback
	}
	labels := pressableLabelsContaining(elements, label)
	if len(labels) == 0 {
		return fallback
	}
	return fmt.Sprintf("Nothing was pressed: press needs an exact label, and none is %q. Pressable labels containing it: %s.", label, strings.Join(labels, ", "))
}

// pressableLabelsContaining returns up to three quoted labels of pressable
// elements that contain label, ignoring case.
func pressableLabelsContaining(elements []computerdomain.UIElement, label string) []string {
	needle := strings.ToLower(label)
	var labels []string
	for _, el := range elements {
		i := strings.LastIndex(el.State, "actions=")
		if i < 0 || !slices.Contains(strings.Split(el.State[i+len("actions="):], ","), "press") ||
			!strings.Contains(strings.ToLower(el.Label), needle) || slices.Contains(labels, strconv.Quote(el.Label)) {
			continue
		}
		labels = append(labels, strconv.Quote(el.Label))
		if len(labels) == 3 {
			break
		}
	}
	return labels
}

func defaultAccessibilityTarget(target string) string {
	if target == "" {
		return "frontmost"
	}
	return target
}

func accessibilityFallback(prefix string, err error) string {
	detail := err.Error()
	switch {
	case errors.Is(err, accessibility.ErrPermission):
		detail = "macOS Accessibility permission is not granted to infer"
	case errors.Is(err, accessibility.ErrElementNotFound):
		detail = "no pressable element matched that label"
	}
	return prefix + ": " + detail + ". Use the Computer screenshot action as fallback."
}

func scaleAccessibilityElements(elements []computerdomain.UIElement, frameW, frameH, screenW, screenH int) {
	if frameW == screenW && frameH == screenH {
		return
	}
	scaleX := float64(frameW) / float64(screenW)
	scaleY := float64(frameH) / float64(screenH)
	for i := range elements {
		elements[i].BBox[0] = int(math.Round(float64(elements[i].BBox[0]) * scaleX))
		elements[i].BBox[1] = int(math.Round(float64(elements[i].BBox[1]) * scaleY))
		elements[i].BBox[2] = int(math.Round(float64(elements[i].BBox[2]) * scaleX))
		elements[i].BBox[3] = int(math.Round(float64(elements[i].BBox[3]) * scaleY))
	}
}

// publishActivity reports the action the executor is about to perform as the
// computer-use activity, with its target in screen coordinates, so a client
// renders it live instead of parsing tool payloads.
func (e *Executor) publishActivity(ctx context.Context, action computerdomain.ActionKind, x, y, screenW, screenH int) {
	e.notifier.Notify(agentdomain.ComputerUseActionEvent{
		ToolCallID:   agentdomain.GetToolCallID(ctx),
		Action:       string(action),
		X:            x,
		Y:            y,
		ScreenWidth:  screenW,
		ScreenHeight: screenH,
	})
}

// publishInput is the computer-use activity hook of one input action, with
// the screen size the activity carries, and its cue on the screen.
func (e *Executor) publishInput(ctx context.Context, a computerdomain.Action, screenW, screenH int) func(computerdomain.ActionKind, int, int) {
	return func(kind computerdomain.ActionKind, x, y int) {
		e.publishActivity(ctx, kind, x, y, screenW, screenH)
		e.cueInput(a, x, y)
	}
}

// cueDriving shows that the agent drives the screen, unless the person holds
// it while the agent only looks.
func (e *Executor) cueDriving() {
	if e.screen == nil || !e.screen.Held() {
		e.cues.Driving()
	}
}

// cueInput draws one input action on the screen: the keys it types, or the
// pointer's way to its target in screen coordinates.
func (e *Executor) cueInput(a computerdomain.Action, x, y int) {
	switch a.Kind {
	case computerdomain.ActionType:
		e.cues.Keys(a.Text)
	case computerdomain.ActionKey:
		e.cues.Keys(a.Combo)
	default:
		e.cues.Pointer(a.Kind, x, y)
	}
}

// awaitScreen parks an input action while the person holds the screen, so it
// runs after hand-back instead of fighting the person's cursor. The wait
// honours the call's context, so a cancelled turn never hangs on a held
// screen. Observations read and never wait. An executor without a wired
// control, as in tests, never waits.
func (e *Executor) awaitScreen(ctx context.Context, kind computerdomain.ActionKind) error {
	if !computerdomain.IsInputAction(kind) || e.screen == nil {
		return nil
	}
	return e.screen.WaitRelease(ctx)
}

// frameRegionToScreen validates a frame-space rectangle and scales it to
// screen coordinates, rounding the size up and clamping it to the screen.
func frameRegionToScreen(r *computerdomain.Region, frameW, frameH, screenW, screenH int) (display.Region, error) {
	if r.Width <= 0 || r.Height <= 0 || r.X < 0 || r.Y < 0 || r.X+r.Width > frameW || r.Y+r.Height > frameH {
		return display.Region{}, fmt.Errorf("region [x=%d y=%d w=%d h=%d] is outside the %dx%d frame space", r.X, r.Y, r.Width, r.Height, frameW, frameH)
	}
	crop := display.Region{
		X:      r.X * screenW / frameW,
		Y:      r.Y * screenH / frameH,
		Width:  int(math.Ceil(float64(r.Width) * float64(screenW) / float64(frameW))),
		Height: int(math.Ceil(float64(r.Height) * float64(screenH) / float64(frameH))),
	}
	crop.Width = min(crop.Width, screenW-crop.X)
	crop.Height = min(crop.Height, screenH-crop.Y)
	return crop, nil
}

// captureRegion re-captures a frame-space rectangle at native resolution,
// downscaled only when it exceeds the annotator image limits.
func captureRegion(ctx context.Context, controller display.DisplayController, r *computerdomain.Region, frameW, frameH, screenW, screenH int) (image.Image, error) {
	crop, err := frameRegionToScreen(r, frameW, frameH, screenW, screenH)
	if err != nil {
		return nil, err
	}

	img, err := controller.CaptureScreen(ctx, &crop)
	if err != nil {
		return nil, err
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if s := math.Min(annotatorMaxLongEdge/float64(max(w, h)), math.Sqrt(annotatorMaxPixels/float64(w*h))); s < 1 {
		img = display.ResizeImage(img, int(float64(w)*s), int(float64(h)*s))
	}
	return img, nil
}

// screenshot captures the screen (or a frame-space region of it at native
// resolution), stores a JPEG on disk for non-vision models, and attaches it
// to the observation.
func (e *Executor) screenshot(ctx context.Context, controller display.DisplayController, target *computerdomain.Target, obs *computerdomain.Observation, screenW, screenH int) error {
	frameW, frameH := obs.Width, obs.Height

	var img image.Image
	var err error
	if target != nil && target.Region != nil {
		img, err = captureRegion(ctx, controller, target.Region, frameW, frameH, screenW, screenH)
		obs.Message = fmt.Sprintf("captured region [x=%d y=%d w=%d h=%d] of the %dx%d frame space", target.Region.X, target.Region.Y, target.Region.Width, target.Region.Height, frameW, frameH)
	} else {
		img, err = controller.CaptureScreen(ctx, nil)
		if err == nil && (img.Bounds().Dx() != frameW || img.Bounds().Dy() != frameH) {
			img = display.ResizeImage(img, frameW, frameH)
		}
		obs.Message = fmt.Sprintf("captured the %dx%d frame", frameW, frameH)
	}
	if err != nil {
		return err
	}

	quality := e.cfg.ComputerUse.Screenshot.Quality
	if quality <= 0 || quality > maxJPEGQuality {
		quality = 85
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return fmt.Errorf("failed to encode screenshot: %w", err)
	}

	obs.Image = &computerdomain.Image{
		Data:     base64.StdEncoding.EncodeToString(buf.Bytes()),
		MimeType: "image/jpeg",
		Path:     saveScreenshot("computer", buf.Bytes()),
	}
	return nil
}

// saveScreenshot writes a JPEG under MediaDir("screenshots") and returns its
// path, or "" when it cannot be saved. Saving is best-effort because the
// inline image still reaches the model.
func saveScreenshot(prefix string, data []byte) string {
	dir, err := config.MediaDir("screenshots")
	if err != nil || os.MkdirAll(dir, 0755) != nil {
		return ""
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.jpeg", prefix, time.Now().UnixNano()))
	if os.WriteFile(path, data, 0644) != nil {
		return ""
	}
	return path
}
