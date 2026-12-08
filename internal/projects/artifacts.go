package projects

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrArtifactName refuses a name that is not one file directly under the
// session's artifacts dir.
var ErrArtifactName = errors.New("an artifact name is one file name under the session's artifacts dir")

// The folders under a computer's ~/.infer/artifacts that files cross the
// daemon binding through: downloads for what arrived from another machine,
// uploads for what is staged to leave it.
const (
	DownloadsDirName = "downloads"
	UploadsDirName   = "uploads"
)

// Artifact is one file a session saved under its artifacts dir.
type Artifact struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// ListArtifacts lists the files directly under dir, newest first. A missing
// dir lists as empty, since a session may have saved nothing yet.
func ListArtifacts(dir string) ([]Artifact, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Artifact{}, nil
	}
	if err != nil {
		return nil, err
	}
	artifacts := make([]Artifact, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		artifacts = append(artifacts, Artifact{Name: entry.Name(), Size: info.Size(), ModifiedAt: info.ModTime()})
	}
	SortNewestFirst(artifacts)
	return artifacts, nil
}

// SortNewestFirst orders artifacts by modification time, newest first, and
// by name among equals.
func SortNewestFirst(artifacts []Artifact) {
	slices.SortFunc(artifacts, func(a, b Artifact) int {
		return cmp.Or(b.ModifiedAt.Compare(a.ModifiedAt), cmp.Compare(a.Name, b.Name))
	})
}

// ArtifactPath is the path of the artifact name under dir, refusing a name
// that names anything but one file directly under it.
func ArtifactPath(dir, name string) (string, error) {
	if name == "" || name != filepath.Base(name) || !filepath.IsLocal(name) {
		return "", ErrArtifactName
	}
	return filepath.Join(dir, name), nil
}

// WriteArtifact writes data as the file name directly under dir, creating the
// dir, and never overwrites: a taken name gets a -2, -3, ... suffix before its
// extension. It returns the path the file landed at.
func WriteArtifact(dir, name string, data []byte) (string, error) {
	path, err := ArtifactPath(dir, name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for attempt := 1; ; attempt++ {
		if attempt > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, attempt, ext))
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = file.Write(data)
		return path, errors.Join(err, file.Close())
	}
}
