package storage

import (
	"context"
	"testing"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	config "github.com/inference-gateway/cli/config"
)

func TestStoresKeepTheInputHistoryDistinct(t *testing.T) {
	ctx := context.Background()
	stores, err := NewStorage(StorageConfig{Type: config.StorageTypeMemory})
	require.NoError(t, err)

	for _, command := range []string{"  ls  ", "ls", "", "   ", "ls -la", "ls", "ls"} {
		require.NoError(t, stores.ShellHistory.AppendHistory(ctx, "/work/app", command))
	}
	require.NoError(t, stores.ShellHistory.AppendHistory(ctx, "/work/other", "ls"))

	history, err := stores.ShellHistory.LoadHistory(ctx, "/work/app", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ls", "ls -la", "ls"}, history)

	history, err = stores.ShellHistory.LoadHistory(ctx, "/work/other", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ls"}, history)
}

func TestJsonlStoresInTheDefaultLayoutShareAProjectsHistory(t *testing.T) {
	ctx := context.Background()
	projects := t.TempDir()
	daemon, err := NewJsonlStorage(JsonlStorageConfig{Path: projects + "/daemon/conversations", ProjectsPath: projects})
	require.NoError(t, err)
	tui, err := NewJsonlStorage(JsonlStorageConfig{Path: projects + "/-work-app/conversations", ProjectsPath: projects})
	require.NoError(t, err)

	require.NoError(t, daemon.AppendHistory(ctx, "/work/app", "from the desktop"))
	require.NoError(t, tui.AppendHistory(ctx, "/work/app", "from the tui"))

	history, err := tui.LoadHistory(ctx, "/work/app", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"from the desktop", "from the tui"}, history)
	assert.FileExists(t, projects+"/-work-app/history/history")

	custom, err := NewJsonlStorage(JsonlStorageConfig{Path: projects + "/custom"})
	require.NoError(t, err)
	require.NoError(t, custom.AppendHistory(ctx, "/work/app", "shared file"))
	assert.FileExists(t, projects+"/history/history")
}
