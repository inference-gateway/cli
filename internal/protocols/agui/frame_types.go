package agui

import (
	"encoding/json"

	aguievents "github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
)

// The AG-UI event type names the wire spells, for matching a raw frame by its
// type. They alias the SDK's, so a caller routing frames never imports the SDK.
const (
	EventTypeRunStarted         = string(aguievents.EventTypeRunStarted)
	EventTypeRunFinished        = string(aguievents.EventTypeRunFinished)
	EventTypeRunError           = string(aguievents.EventTypeRunError)
	EventTypeCustom             = string(aguievents.EventTypeCustom)
	EventTypeMessagesSnapshot   = string(aguievents.EventTypeMessagesSnapshot)
	EventTypeTextMessageContent = string(aguievents.EventTypeTextMessageContent)
)

// FrameType is the type a raw frame declares, empty when it declares none or
// does not parse.
func FrameType(frame []byte) string {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(frame, &head)
	return head.Type
}
