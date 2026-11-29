package cues

import (
	"sync"

	dbus "github.com/godbus/dbus/v5"

	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
)

const (
	shellName  = "org.gnome.Shell"
	cuesPath   = "/com/inference_gateway/Computer"
	cuesMethod = "com.inference_gateway.Computer.Cues."
)

// Shell draws the cues through the computer image's shell extension, which
// answers on GNOME Shell's own bus name. A desktop without the extension or a
// session bus shows none, as every call is sent without waiting for a reply.
type Shell struct {
	once   sync.Once
	object dbus.BusObject
}

// NewShell returns the cues of the GNOME Shell session this process runs in.
func NewShell() computerdomain.ScreenCues {
	return &Shell{}
}

func (s *Shell) Driving() {
	s.send("Driving")
}

func (s *Shell) Pointer(kind computerdomain.ActionKind, x, y int) {
	s.send("Pointer", string(kind), int32(x), int32(y))
}

func (s *Shell) Keys(text string) {
	s.send("Keys", text)
}

func (s *Shell) Clear() {
	s.send("Clear")
}

func (s *Shell) send(method string, args ...any) {
	s.once.Do(func() {
		if conn, err := dbus.SessionBus(); err == nil {
			s.object = conn.Object(shellName, cuesPath)
		}
	})
	if s.object != nil {
		s.object.Go(cuesMethod+method, dbus.FlagNoReplyExpected, nil, args...)
	}
}
