package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	semver "golang.org/x/mod/semver"

	config "github.com/inference-gateway/cli/config"
)

// Routes that only exist when the matching gateway API is enabled.
const (
	speechRoute         = "/v1/audio/speech"
	transcriptionsRoute = "/v1/audio/transcriptions"
)

// modelsModalityFiltersVersion is the first gateway release whose GET
// /v1/models honours input_modalities and output_modalities and lists its
// built-in engines as local/ models while their gate is on.
const modelsModalityFiltersVersion = "v0.71.0"

// gatewayCapability is the supervisor half of a gateway API switch: the flag a
// started gateway gets, the /v1/models query that lists a model only when the
// API is served, and the route an older gateway answers 404 on when it is off.
// Only engine-backed APIs probe, since provider models are listed whatever the
// gates say and only the local/ engines follow them - "" means always served.
type gatewayCapability struct {
	config.GatewayCapability
	envVar string
	probe  string
	route  string
}

var gatewayCapabilities = []gatewayCapability{
	{config.GatewayVision, "VISION_ENABLED", "", ""},
	{config.GatewayImages, "IMAGES_ENABLED", "", ""},
	{config.GatewayVideos, "VIDEOS_ENABLED", "provider=local&output_modalities=video", ""},
	{config.GatewayDecisions, "DECISIONS_ENABLED", "", ""},
	{config.GatewayTranscriptions, "TRANSCRIPTIONS_ENABLED", "provider=local&input_modalities=audio&output_modalities=text", transcriptionsRoute},
	{config.GatewayAudio, "AUDIO_ENABLED", "provider=local&output_modalities=audio", speechRoute},
}

// capabilityEnv is the environment that switches on every gateway API this
// session needs, plus the speech engine's download policy when audio is among them.
func (gm *Supervisor) capabilityEnv() []string {
	var env []string
	for _, capability := range gatewayCapabilities {
		if capability.Needed(gm.config) {
			env = append(env, capability.envVar+"=true")
		}
	}
	if gm.config.NeedsGatewayAudio() {
		env = append(env, fmt.Sprintf("AUDIO_LOCAL_AUTO_DOWNLOAD=%t", gm.config.TextToSpeech.AutoDownload))
	}
	return env
}

// needsAPIRestart reports whether an already-running gateway must be restarted
// because this session needs an API it was started without.
func (gm *Supervisor) needsAPIRestart(ctx context.Context) bool {
	filtersModels := semver.Compare("v"+gm.Version(ctx), modelsModalityFiltersVersion) >= 0
	for _, capability := range gatewayCapabilities {
		if capability.Needed(gm.config) && !gm.capabilityServed(capability, filtersModels) {
			return true
		}
	}
	return false
}

// shortcut: the route probe only covers audio and transcriptions and assumes every other API is served, delete it once the CLI's minimum supported gateway reaches modelsModalityFiltersVersion.
func (gm *Supervisor) capabilityServed(capability gatewayCapability, filtersModels bool) bool {
	if capability.probe == "" {
		return true
	}
	if filtersModels {
		return gm.modelsListed(capability.probe)
	}
	return capability.route == "" || gm.routeServed(capability.route)
}

// modelsListed asks GET /v1/models with a modality filter. The gateway lists
// an API's models only while it is served, so an empty page means it is off.
// Anything but a page (an error, a 401, ...) counts as served, like routeServed.
func (gm *Supervisor) modelsListed(probe string) bool {
	url := strings.TrimSuffix(gm.config.Gateway.URL, "/") + "/v1/models?" + probe
	client := &http.Client{Timeout: 2 * time.Second, Transport: gm.transport}
	resp, err := client.Get(url)
	if err != nil {
		return true
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return true
	}
	var page struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return true
	}
	return len(page.Data) > 0
}

// routeServed probes a POST route on the running gateway. A gated route only
// exists when its API is enabled, so a 404 means the API is off. Any other
// response (400, 401, 503, ...) means it is served.
func (gm *Supervisor) routeServed(route string) bool {
	url := strings.TrimSuffix(gm.config.Gateway.URL, "/") + route
	client := &http.Client{Timeout: 2 * time.Second, Transport: gm.transport}
	resp, err := client.Post(url, "application/json", strings.NewReader("{}"))
	if err != nil {
		return true
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode != http.StatusNotFound
}
