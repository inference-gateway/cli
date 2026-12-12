package agentfile

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"jeff": true, "code-reviewer": true, "a_1": true, "": false, "Jeff": false, "two words": false, strings.Repeat("a", 65): false} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
}
