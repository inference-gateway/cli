package agents

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	require "github.com/stretchr/testify/require"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	agentfile "github.com/inference-gateway/cli/internal/agentfile"
)

func TestRevisionsListAndRevertAnAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".infer", "agents")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	agent := filepath.Join(dir, "mia.md")
	require.NoError(t, os.WriteFile(agent, []byte("---\nname: mia\n---\nfirst rules\n"), 0o644))

	c := &command{state: runtime.NewState(), renderer: output.NewRenderer()}
	listCmd := c.newRevisionsCommand()
	out := &bytes.Buffer{}
	listCmd.SetOut(out)
	listCmd.SetArgs([]string{"mia", "--format", "json"})
	require.NoError(t, listCmd.ExecuteContext(t.Context()))
	require.Equal(t, "[]\n", out.String(), "an untouched agent has no revision")

	_, err := agentfile.Write(dir, agentfile.Spec{Name: "mia", Role: "tester"}, true)
	require.NoError(t, err)

	out.Reset()
	listCmd = c.newRevisionsCommand()
	listCmd.SetOut(out)
	listCmd.SetArgs([]string{"mia", "--format", "json"})
	require.NoError(t, listCmd.ExecuteContext(t.Context()))
	var listed []agentfile.Revision
	require.NoError(t, json.Unmarshal(out.Bytes(), &listed))
	require.Len(t, listed, 1)

	revertCmd := c.newRevertCommand()
	revertCmd.SetOut(&bytes.Buffer{})
	revertCmd.SetArgs([]string{"mia"})
	require.NoError(t, revertCmd.ExecuteContext(t.Context()))
	data, err := os.ReadFile(agent)
	require.NoError(t, err)
	require.Contains(t, string(data), "first rules")

	revertCmd = c.newRevertCommand()
	revertCmd.SetOut(&bytes.Buffer{})
	revertCmd.SetArgs([]string{"jeff"})
	require.ErrorIs(t, revertCmd.ExecuteContext(t.Context()), agentfile.ErrNoRevision)
}
