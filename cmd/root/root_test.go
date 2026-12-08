package root

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	require "github.com/stretchr/testify/require"

	fang "charm.land/fang/v2"
	lipgloss "charm.land/lipgloss/v2"

	output "github.com/inference-gateway/cli/cmd/output"
)

func TestCommandTopology(t *testing.T) {
	command := NewCommand()
	want := []string{
		"agents", "artifacts", "avatars", "binaries", "chat", "compute", "config", "conversation-title", "conversations", "daemon", "debug", "env",
		"export", "gateway", "gpu", "headless", "init", "insights", "keybindings", "mcp", "migrate", "models", "plans",
		"plugins", "reset", "rooms", "sessions", "shortcuts", "skills", "stats", "status", "tools", "traces", "version", "workspaces",
	}
	got := make([]string, 0, len(command.Commands()))
	for _, child := range command.Commands() {
		got = append(got, child.Name())
	}
	slices.Sort(got)
	slices.Sort(want)
	require.Equal(t, want, got)

	chatCommand, _, err := command.Find([]string{"chat"})
	require.NoError(t, err)
	require.Equal(t, "true", chatCommand.Annotations[output.TUICommandAnnotation])
	headlessCommand, _, err := command.Find([]string{"headless"})
	require.NoError(t, err)
	require.Empty(t, headlessCommand.Annotations[output.TUICommandAnnotation])

	for _, path := range [][]string{{"agents", "add"}, {"compute", "gpus", "provision"}, {"config", "set"}, {"gateway", "install"}, {"gpu", "provision"}, {"mcp", "list"}, {"models", "download"}, {"reset", "confirm"}} {
		found, _, err := command.Find(path)
		require.NoError(t, err)
		require.Equal(t, path[len(path)-1], found.Name())
	}
}

func TestNewCommandReturnsIndependentTrees(t *testing.T) {
	first := NewCommand()
	second := NewCommand()
	require.NotSame(t, first, second)
	firstChat, _, err := first.Find([]string{"chat"})
	require.NoError(t, err)
	secondChat, _, err := second.Find([]string{"chat"})
	require.NoError(t, err)
	require.NotSame(t, firstChat, secondChat)
}

func TestPrintError_KeepsTheCaseOfTheMessage(t *testing.T) {
	var out bytes.Buffer
	styles := fang.Styles{ErrorText: lipgloss.NewStyle().Transform(strings.ToUpper)}

	printError(&out, styles, errors.New("--model is required"))

	require.Contains(t, out.String(), "--model is required")
}
