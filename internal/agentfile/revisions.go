package agentfile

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

// RevisionsDirName holds, under an agents dir, one folder per agent with
// the versions of its file that a later write replaced, newest by name. The
// desktop keeps the same layout when it writes an agent file itself.
const RevisionsDirName = ".revisions"

const (
	revisionsKept  = 20
	revisionLayout = "20060102-150405.000"
)

// ErrNoRevision says the agent has no revision to list or revert to.
var ErrNoRevision = errors.New("no revision kept for this agent")

// Revision is one kept version of an agent file, named by the time the
// write that replaced it happened.
type Revision struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Time time.Time `json:"time"`
	Size int64     `json:"size"`
}

// KeepRevision copies dir/<name>.md into the agent's revisions folder
// before a write replaces it and prunes the oldest past the cap. It returns
// the revision's path, or "" when there was no file to keep.
func KeepRevision(dir, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, name+".md"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	folder := revisionsDir(dir, name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	path := freeRevisionPath(folder, time.Now())
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, pruneRevisions(dir, name)
}

// freeRevisionPath names the revision after the moment at, stepping forward a
// millisecond past any revision written in the same one, so none is overwritten.
func freeRevisionPath(folder string, at time.Time) string {
	for {
		path := filepath.Join(folder, at.Format(revisionLayout)+".md")
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return path
		}
		at = at.Add(time.Millisecond)
	}
}

// ListRevisions lists the kept versions of dir/<name>.md, newest first.
func ListRevisions(dir, name string) ([]Revision, error) {
	entries, err := os.ReadDir(revisionsDir(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	revisions := make([]Revision, 0, len(entries))
	for _, entry := range entries {
		stem, isRevision := strings.CutSuffix(entry.Name(), ".md")
		at, parseErr := time.ParseInLocation(revisionLayout, stem, time.Local)
		info, infoErr := entry.Info()
		if !isRevision || parseErr != nil || infoErr != nil {
			continue
		}
		revisions = append(revisions, Revision{Name: stem, Path: filepath.Join(revisionsDir(dir, name), entry.Name()), Time: at, Size: info.Size()})
	}
	slices.SortFunc(revisions, func(a, b Revision) int { return cmp.Compare(b.Name, a.Name) })
	return revisions, nil
}

// Revert writes the revision back as dir/<name>.md, keeping the file it
// replaces as a revision of its own. An empty revision is the newest one.
func Revert(dir, name, revision string) (Revision, error) {
	revisions, err := ListRevisions(dir, name)
	if err != nil {
		return Revision{}, err
	}
	index := slices.IndexFunc(revisions, func(r Revision) bool { return revision == "" || r.Name == revision })
	if index < 0 {
		return Revision{}, fmt.Errorf("%w: %s %q", ErrNoRevision, name, revision)
	}
	chosen := revisions[index]
	data, err := os.ReadFile(chosen.Path)
	if err != nil {
		return Revision{}, err
	}
	if _, err := KeepRevision(dir, name); err != nil {
		return Revision{}, err
	}
	return chosen, os.WriteFile(filepath.Join(dir, name+".md"), data, 0o644)
}

func revisionsDir(dir, name string) string {
	return filepath.Join(dir, RevisionsDirName, name)
}

func pruneRevisions(dir, name string) error {
	revisions, err := ListRevisions(dir, name)
	if err != nil {
		return err
	}
	for _, stale := range revisions[min(len(revisions), revisionsKept):] {
		if err := os.Remove(stale.Path); err != nil {
			return err
		}
	}
	return nil
}
