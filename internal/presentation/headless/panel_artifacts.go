package headless

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	formatting "github.com/inference-gateway/cli/internal/platform/formatting"
	projects "github.com/inference-gateway/cli/internal/projects"
)

// The panel frames the chat TUI browses a session's artifacts with, answered
// by the worker of the workspace that owns the session.
const (
	inboundListArtifacts = "list_artifacts"
	inboundReadArtifact  = "read_artifact"
	inboundWriteDownload = "write_download"

	outboundArtifacts       = "artifacts"
	outboundArtifact        = "artifact"
	outboundDownloadWritten = "download_written"
)

// The folders under this computer's ~/.infer/artifacts that files cross the
// binding through: downloads for what clients push here, uploads for what
// the agent or a person here stages for clients to pull.
const (
	downloadsDirName = "downloads"
	uploadsDirName   = "uploads"
)

// artifactsFrame answers list_artifacts with the session's files, newest first.
type artifactsFrame struct {
	Type      string              `json:"type"`
	ID        string              `json:"id"`
	Artifacts []projects.Artifact `json:"artifacts"`
	Error     string              `json:"error,omitempty"`
}

// artifactFrame answers read_artifact with the file's bytes in base64.
type artifactFrame struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Data  string `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// downloadWrittenFrame answers write_download with where the file landed.
type downloadWrittenFrame struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

// artifacts answers the artifact frames from the session's artifacts dir in
// this worker's project, from this computer's uploads folder, and from its
// tmp media dir by absolute path, and writes downloads onto this computer.
type artifacts struct {
	write        frameWriter
	dir          func(sessionID string) string
	mediaDir     func() string
	transfersDir func() string
	maxBytes     int64
	maxDownload  int64
}

func (a *artifacts) list(id string) {
	listed, err := projects.ListArtifacts(a.dir(id))
	if err != nil {
		a.write(artifactsFrame{Type: outboundArtifacts, ID: id, Artifacts: []projects.Artifact{}, Error: err.Error()})
		return
	}
	uploads, err := projects.ListArtifacts(a.uploadsDir())
	if err != nil {
		a.write(artifactsFrame{Type: outboundArtifacts, ID: id, Artifacts: []projects.Artifact{}, Error: err.Error()})
		return
	}
	listed = append(listed, uploads...)
	projects.SortNewestFirst(listed)
	a.write(artifactsFrame{Type: outboundArtifacts, ID: id, Artifacts: listed})
}

func (a *artifacts) uploadsDir() string {
	return filepath.Join(a.transfersDir(), uploadsDirName)
}

// writeDownload lands one base64 file in this computer's downloads folder,
// never over an existing name, and refuses one over daemon.max_download_mb.
func (a *artifacts) writeDownload(id, name, data string) {
	path, size, err := a.store(name, data)
	if err != nil {
		a.write(downloadWrittenFrame{Type: outboundDownloadWritten, ID: id, Name: name, Error: err.Error()})
		return
	}
	a.write(downloadWrittenFrame{Type: outboundDownloadWritten, ID: id, Name: filepath.Base(path), Path: path, Size: size})
}

func (a *artifacts) store(name, data string) (string, int64, error) {
	content, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", 0, fmt.Errorf("data is not base64: %w", err)
	}
	size := int64(len(content))
	if size > a.maxDownload {
		return "", 0, fmt.Errorf("%s is %s, over the %s a download may be - raise daemon.max_download_mb to take it", name, formatting.FormatBytes(size), formatting.FormatBytes(a.maxDownload))
	}
	path, err := projects.WriteArtifact(filepath.Join(a.transfersDir(), downloadsDirName), name, content)
	return path, size, err
}

// read answers with the artifact's bytes. ponytail: one base64 frame of up to
// daemon.max_artifact_mb, held in memory whole - chunk like teleport_chunk when
// artifacts outgrow it.
func (a *artifacts) read(id, name string) {
	data, err := a.load(id, name)
	if err != nil {
		a.write(artifactFrame{Type: outboundArtifact, ID: id, Name: name, Error: err.Error()})
		return
	}
	a.write(artifactFrame{Type: outboundArtifact, ID: id, Name: name, Data: base64.StdEncoding.EncodeToString(data)})
}

func (a *artifacts) load(id, name string) ([]byte, error) {
	path, err := a.resolve(id, name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, projects.ErrArtifactName
	}
	if info.Size() > a.maxBytes {
		return nil, fmt.Errorf("%s is %s, over the %s a frame carries - raise daemon.max_artifact_mb to read it", name, formatting.FormatBytes(info.Size()), formatting.FormatBytes(a.maxBytes))
	}
	return os.ReadFile(path)
}

// resolve confines a bare name to the session's artifacts dir, else to this
// computer's uploads folder, and an absolute path to the tmp media dir, where
// the media tools write.
func (a *artifacts) resolve(id, name string) (string, error) {
	if !filepath.IsAbs(name) {
		path, err := projects.ArtifactPath(a.dir(id), name)
		if err != nil {
			return "", err
		}
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			return projects.ArtifactPath(a.uploadsDir(), name)
		}
		return path, nil
	}
	root := a.mediaDir()
	clean := filepath.Clean(name)
	rel, err := filepath.Rel(root, clean)
	if root == "" || err != nil || !filepath.IsLocal(rel) {
		return "", projects.ErrArtifactName
	}
	return clean, nil
}
