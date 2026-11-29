//go:build !linux

package cues

import (
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
)

// NewShell returns no cues: only a GNOME Shell session on Linux draws them.
func NewShell() computerdomain.ScreenCues {
	return computerdomain.NoScreenCues{}
}
