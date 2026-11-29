package infrastructure

import (
	"errors"
	"testing"

	config "github.com/inference-gateway/cli/config"
)

func TestStartRefusesTheScreenWithoutAccess(t *testing.T) {
	denied := errors.New("screen recording permission is not granted")
	server := NewScreenshotServer(&config.Config{}, nil, "session")
	server.access = func() error { return denied }

	if err := server.Start(); !errors.Is(err, denied) {
		t.Fatalf("Start() = %v, want the refusal", err)
	}
	if server.Port() != 0 || server.captureCtx != nil {
		t.Fatal("a refused start must neither listen nor capture")
	}
}
