package tools

import (
	"os"
	"path/filepath"
	"testing"

	require "github.com/stretchr/testify/require"
)

func TestAgentRevisionsKeepListAndRevert(t *testing.T) {
	dir := t.TempDir()
	agent := filepath.Join(dir, "mia.md")

	kept, err := KeepAgentRevision(dir, "mia")
	require.NoError(t, err)
	require.Empty(t, kept, "nothing to keep before the agent exists")

	require.NoError(t, os.WriteFile(agent, []byte("first"), 0o644))
	kept, err = KeepAgentRevision(dir, "mia")
	require.NoError(t, err)
	require.FileExists(t, kept)
	require.NoError(t, os.WriteFile(agent, []byte("second"), 0o644))

	revisions, err := ListAgentRevisions(dir, "mia")
	require.NoError(t, err)
	require.Len(t, revisions, 1)
	require.Equal(t, filepath.Base(kept), revisions[0].Name+".md")

	reverted, err := RevertAgent(dir, "mia", "")
	require.NoError(t, err)
	require.Equal(t, revisions[0].Name, reverted.Name)
	data, err := os.ReadFile(agent)
	require.NoError(t, err)
	require.Equal(t, "first", string(data))

	revisions, err = ListAgentRevisions(dir, "mia")
	require.NoError(t, err)
	require.Len(t, revisions, 2, "the reverted file is kept as a revision too")

	_, err = RevertAgent(dir, "mia", "never")
	require.ErrorIs(t, err, ErrNoAgentRevision)
	_, err = RevertAgent(dir, "jeff", "")
	require.ErrorIs(t, err, ErrNoAgentRevision)
}

func TestKeepAgentRevisionPrunesPastTheCap(t *testing.T) {
	dir := t.TempDir()
	folder := agentRevisionsDir(dir, "mia")
	require.NoError(t, os.MkdirAll(folder, 0o755))
	for i := range agentRevisionsKept {
		stale := filepath.Join(folder, "20200101-"+string(rune('0'+i/10))+string(rune('0'+i%10))+"0000.000.md")
		require.NoError(t, os.WriteFile(stale, []byte("old"), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mia.md"), []byte("now"), 0o644))

	_, err := KeepAgentRevision(dir, "mia")
	require.NoError(t, err)

	revisions, err := ListAgentRevisions(dir, "mia")
	require.NoError(t, err)
	require.Len(t, revisions, agentRevisionsKept)
	require.NotEqual(t, "20200101-000000.000", revisions[len(revisions)-1].Name, "the oldest is gone")
}
