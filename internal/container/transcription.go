package container

import (
	"context"
	"net/http"
	"sync"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentinfra "github.com/inference-gateway/cli/internal/agent/infrastructure"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	gateway "github.com/inference-gateway/cli/internal/gateway"
	containerruntime "github.com/inference-gateway/cli/internal/platform/container"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	telemetry "github.com/inference-gateway/cli/internal/platform/telemetry"
)

// NewTranscriptionService returns the transcriber the daemon hands Telegram
// voice notes to. It starts the gateway, or joins the running one, on its
// first transcription, so a daemon that never receives one never does, and it
// tries again after a failed start.
func NewTranscriptionService(cfg *config.Config) agentdomain.TranscriptionService {
	return &daemonTranscriber{cfg: cfg}
}

type daemonTranscriber struct {
	cfg     *config.Config
	mu      sync.Mutex
	service agentdomain.TranscriptionService
}

func (d *daemonTranscriber) Transcribe(ctx context.Context, audioPath string, words bool) (agentdomain.Transcript, error) {
	service, err := d.gatewayService()
	if err != nil {
		return agentdomain.Transcript{}, err
	}
	return service.Transcribe(ctx, audioPath, words)
}

func (d *daemonTranscriber) gatewayService() (agentdomain.TranscriptionService, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.service != nil {
		return d.service, nil
	}
	sessionID := convdomain.GenerateSessionID()
	runtime, err := containerruntime.NewContainerRuntime(string(sessionID), containerruntime.RuntimeType(d.cfg.ContainerRuntime.Type))
	if err != nil {
		logger.Warn("voice transcription starts the gateway without a container runtime", "error", err)
	}
	supervisor := gateway.NewSupervisor(sessionID, d.cfg, runtime)
	if err := supervisor.EnsureStarted(); err != nil {
		return nil, err
	}
	transport := gateway.Transport(d.cfg.Gateway.TLS)
	d.service = agentinfra.NewTranscriptionService(d.cfg, agentinfra.GatewayEndpoint{
		Client: &http.Client{Transport: telemetry.PropagationTransport(transport)},
		URL:    gatewayBaseURL(d.cfg, supervisor),
		APIKey: d.cfg.Gateway.APIKey,
	})
	return d.service, nil
}
