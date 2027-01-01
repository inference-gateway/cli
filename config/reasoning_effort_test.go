package config

import "testing"

func TestConfigValidate_ReasoningEffort(t *testing.T) {
	valid := append([]string{"", "none"}, ReasoningEffortLevels...)
	for _, v := range valid {
		cfg := DefaultConfig()
		cfg.Agent.ReasoningEffort = v
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() with reasoning_effort %q returned error: %v", v, err)
		}
	}

	cfg := DefaultConfig()
	cfg.Agent.ReasoningEffort = "bogus"
	if err := cfg.Validate(); err == nil {
		t.Error("Validate() with reasoning_effort \"bogus\" should return an error")
	}
}
