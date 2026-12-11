package tools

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

// AgentRevisionsDirName holds, under an agents dir, one folder per agent with
// the versions of its file that a later write replaced, newest by name. The
// desktop keeps the same layout when it writes an agent file itself.
const AgentRevisionsDirName = ".revisions"

const (
	agentRevisionsKept  = 20
	agentRevisionLayout = "20060102-150405.000"
)

// ErrNoAgentRevision says the agent has no revision to list or revert to.
var ErrNoAgentRevision = errors.New("no revision kept for this agent")

// AgentRevision is one kept version of an agent file, named by the time the
// write that replaced it happened.
type AgentRevision struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Time time.Time `json:"time"`
	Size int64     `json:"size"`
}

// KeepAgentRevision copies dir/<name>.md into the agent's revisions folder
// before a write replaces it and prunes the oldest past the cap. It returns
// the revision's path, or "" when there was no file to keep.
func KeepAgentRevision(dir, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, name+".md"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	folder := agentRevisionsDir(dir, name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	path := freeRevisionPath(folder, time.Now())
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, pruneAgentRevisions(dir, name)
}

// freeRevisionPath names the revision after the moment at, stepping forward a
// millisecond past any revision written in the same one, so none is overwritten.
func freeRevisionPath(folder string, at time.Time) string {
	for {
		path := filepath.Join(folder, at.Format(agentRevisionLayout)+".md")
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return path
		}
		at = at.Add(time.Millisecond)
	}
}

// ListAgentRevisions lists the kept versions of dir/<name>.md, newest first.
func ListAgentRevisions(dir, name string) ([]AgentRevision, error) {
	entries, err := os.ReadDir(agentRevisionsDir(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	revisions := make([]AgentRevision, 0, len(entries))
	for _, entry := range entries {
		stem, isRevision := strings.CutSuffix(entry.Name(), ".md")
		at, parseErr := time.ParseInLocation(agentRevisionLayout, stem, time.Local)
		info, infoErr := entry.Info()
		if !isRevision || parseErr != nil || infoErr != nil {
			continue
		}
		revisions = append(revisions, AgentRevision{Name: stem, Path: filepath.Join(agentRevisionsDir(dir, name), entry.Name()), Time: at, Size: info.Size()})
	}
	slices.SortFunc(revisions, func(a, b AgentRevision) int { return cmp.Compare(b.Name, a.Name) })
	return revisions, nil
}

// RevertAgent writes the revision back as dir/<name>.md, keeping the file it
// replaces as a revision of its own. An empty revision is the newest one.
func RevertAgent(dir, name, revision string) (AgentRevision, error) {
	revisions, err := ListAgentRevisions(dir, name)
	if err != nil {
		return AgentRevision{}, err
	}
	index := slices.IndexFunc(revisions, func(r AgentRevision) bool { return revision == "" || r.Name == revision })
	if index < 0 {
		return AgentRevision{}, fmt.Errorf("%w: %s %q", ErrNoAgentRevision, name, revision)
	}
	chosen := revisions[index]
	data, err := os.ReadFile(chosen.Path)
	if err != nil {
		return AgentRevision{}, err
	}
	if _, err := KeepAgentRevision(dir, name); err != nil {
		return AgentRevision{}, err
	}
	return chosen, os.WriteFile(filepath.Join(dir, name+".md"), data, 0o644)
}

func agentRevisionsDir(dir, name string) string {
	return filepath.Join(dir, AgentRevisionsDirName, name)
}

func pruneAgentRevisions(dir, name string) error {
	revisions, err := ListAgentRevisions(dir, name)
	if err != nil {
		return err
	}
	for _, stale := range revisions[min(len(revisions), agentRevisionsKept):] {
		if err := os.Remove(stale.Path); err != nil {
			return err
		}
	}
	return nil
}
