package config

// GatewayCapability is a gateway API the CLI switches on. Needed reports
// whether a config uses it, SpecKey names the operator Gateway block that
// enables it ("" when the CRD has none), and Switches are the INFER_* workspace
// variables that imply it. The supervisor adds the gateway flag and the probe.
type GatewayCapability struct {
	Needed   func(*Config) bool
	SpecKey  string
	Switches []string
}

var (
	GatewayVision         = GatewayCapability{Needed: func(c *Config) bool { return c.Gateway.VisionEnabled }}
	GatewayImages         = GatewayCapability{Needed: (*Config).NeedsGatewayImages}
	GatewayVideos         = GatewayCapability{Needed: (*Config).NeedsGatewayVideos}
	GatewayDecisions      = GatewayCapability{Needed: (*Config).NeedsGatewayDecisions}
	GatewayTranscriptions = GatewayCapability{
		Needed:   (*Config).NeedsGatewayTranscriptions,
		SpecKey:  "transcriptions",
		Switches: []string{"INFER_TRANSCRIBE_ENABLED", "INFER_SPEECH_TO_TEXT_ENABLED"},
	}
	GatewayAudio = GatewayCapability{
		Needed:   (*Config).NeedsGatewayAudio,
		SpecKey:  "audio",
		Switches: []string{"INFER_TEXT_TO_SPEECH_ENABLED", "INFER_TEXT_TO_MUSIC_ENABLED", "INFER_TEXT_TO_SFX_ENABLED"},
	}
)

// GatewayCapabilities lists every capability in the order their switches are
// passed to a gateway the CLI starts.
var GatewayCapabilities = []GatewayCapability{GatewayVision, GatewayImages, GatewayVideos, GatewayDecisions, GatewayTranscriptions, GatewayAudio}

// NeedsGatewayImages reports whether the gateway must serve its Images API
// (IMAGES_ENABLED=true): image generation, editing or variation.
func (c *Config) NeedsGatewayImages() bool {
	return c.Tools.ImageGeneration.Enabled || c.Tools.ImageEdit.Enabled || c.Tools.ImageVariation.Enabled
}
