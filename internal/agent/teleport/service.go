package teleport

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentinfra "github.com/inference-gateway/cli/internal/agent/infrastructure"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	projects "github.com/inference-gateway/cli/internal/projects"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	sessions "github.com/inference-gateway/cli/internal/sessions"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

// The lease cadence: an owned row is renewed every heartbeat and lapses
// ownedLeaseTTL after the last one, unless the daemon is a long-lived
// workspace whose idle exit says how long its sessions stay its own.
const (
	leaseHeartbeat = 30 * time.Second
	ownedLeaseTTL  = 90 * time.Second
	leaseGrace     = 5 * time.Minute
	probeTimeout   = 5 * time.Second
)

// Config is what the daemon tells the service about itself. Build identifies
// its binary, LeaseBackend names the lease store's storage type, StateDir keeps
// what it remembers about sessions it sent away, Denies keeps sandbox-denied
// files out of a checkpoint, and VoiceSamplesDir is the voice library a
// teleport may carry.
type Config struct {
	Identity        string
	ProjectsRoot    string
	IdleExit        time.Duration
	Version         string
	Build           string
	StorageID       string
	LeaseBackend    config.StorageType
	Handshake       agui.Handshake
	Entries         []config.WorkspaceEntry
	StateDir        string
	Denies          func(projectDir, absPath string) bool
	VoiceSamplesDir string
}

// Deps are the collaborators the service orchestrates.
type Deps struct {
	Leases     agentdomain.LeaseStore
	Workspaces []agentdomain.Workspace
	Keyring    *agentinfra.Keyring
	Launch     sessionsdomain.LaunchWorker
}

// Service runs agents on workspaces: it decides where a thread's worker runs
// (the launch seam the registry calls), teleports sessions between workspaces, and
// receives the sessions other daemons teleport here.
type Service struct {
	cfg        Config
	me         string
	leases     agentdomain.LeaseStore
	workspaces map[string]agentdomain.Workspace
	entries    map[string]config.WorkspaceEntry
	keyring    *agentinfra.Keyring
	launch     sessionsdomain.LaunchWorker
	dial       agentinfra.PeerDialer
	registry   *sessions.Registry

	mu            sync.Mutex
	teleports     map[string]teleportRun
	conversations map[string]string
	imports       map[string]*pendingImport
	installed     map[string]agentdomain.Lease
	returns       map[string]sessionsdomain.ThreadKey
	credentials   map[string][]string
}

// New builds the service. AttachRegistry must follow once the registry exists,
// since the registry itself is built over LaunchWorker.
func New(cfg Config, deps Deps) *Service {
	s := &Service{
		cfg:           cfg,
		me:            cfg.Identity,
		leases:        deps.Leases,
		workspaces:    make(map[string]agentdomain.Workspace, len(deps.Workspaces)),
		entries:       make(map[string]config.WorkspaceEntry, len(cfg.Entries)),
		keyring:       deps.Keyring,
		launch:        deps.Launch,
		dial:          agentinfra.PeerDialer{Me: cfg.Identity, Handshake: cfg.Handshake},
		teleports:     make(map[string]teleportRun),
		conversations: make(map[string]string),
		imports:       make(map[string]*pendingImport),
		installed:     make(map[string]agentdomain.Lease),
		returns:       make(map[string]sessionsdomain.ThreadKey),
		credentials:   make(map[string][]string),
	}
	for _, workspace := range deps.Workspaces {
		s.workspaces[workspace.Name()] = workspace
	}
	for _, entry := range cfg.Entries {
		s.entries[entry.Name] = entry
	}
	s.noteLeaseStorage()
	return s
}

// noteLeaseStorage says once, for a daemon with a remote workspace, that
// per-machine lease storage leaves a window where a crash mid-teleport has
// both daemons believe they own the session.
func (s *Service) noteLeaseStorage() {
	backend := s.cfg.LeaseBackend
	if backend != config.StorageTypeJsonl && backend != config.StorageTypeMemory {
		return
	}
	for _, workspace := range s.workspaces {
		if workspace.Kind() != agentdomain.WorkspaceKindLocal {
			logger.Warn("teleports run on per-machine lease storage - a crash mid-saga can leave both daemons believing they own the session, point storage.type at a shared backend to close the window", "backend", backend)
			return
		}
	}
}

// AttachRegistry hands the service the thread registry its teleports quiesce,
// ask and notify.
func (s *Service) AttachRegistry(registry *sessions.Registry) {
	s.registry = registry
}

// AckAttrs are the facts the binding's ack declares about this daemon.
func (s *Service) AckAttrs() map[string]any {
	return map[string]any{
		agentinfra.AttrWorkspace: s.me,
		agentinfra.AttrVersion:   s.cfg.Version,
		agentinfra.AttrBuild:     s.cfg.Build,
		agentinfra.AttrStorageID: s.cfg.StorageID,
	}
}

// Handle claims the workspaces and teleports frames: the client requests, and
// the peer frames when the connection is another daemon's, whichever protocol
// the connection rides.
func (s *Service) Handle(conn agentinfra.PeerConn, frame []byte) bool {
	var f clientFrame
	if json.Unmarshal(frame, &f) != nil {
		return false
	}
	switch f.Type {
	case frameListWorkspaces:
		go s.listWorkspaces(conn)
	case frameTeleportSession:
		go s.startTeleport(conn, f)
	case frameTeleportCancel:
		s.cancelTeleport(f.TeleportID)
	case frameTeleportChunk, frameTeleportImport, frameTeleportAbort, frameTeleportReturn, frameTeleportReturned:
		if conn.Kind() != agentinfra.PeerClientKind {
			logger.Warn("teleport refused a peer frame from a client that is not a daemon", "client", conn.Kind(), "frame", f.Type)
			return true
		}
		s.receive(conn, f.Type, frame)
	default:
		return false
	}
	return true
}

// listWorkspaces answers list_workspaces with every workspace's reachability,
// this daemon first, probing the others in parallel.
func (s *Service) listWorkspaces(conn agentinfra.PeerConn) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout+time.Second)
	defer cancel()
	names := slices.Sorted(maps.Keys(s.workspaces))
	statuses := make([]agentdomain.WorkspaceStatus, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { statuses[i] = s.workspaces[name].Probe(ctx) })
	}
	wg.Wait()
	slices.SortStableFunc(statuses, func(a, b agentdomain.WorkspaceStatus) int {
		return boolRank(b.Kind == agentdomain.WorkspaceKindLocal) - boolRank(a.Kind == agentdomain.WorkspaceKindLocal)
	})
	conn.Deliver(encode(workspacesFrame{Type: frameWorkspaces, Workspaces: statuses}))
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// StopSession handles a client dropping a session: when a remote workspace owns
// it, the session's runtime there is deleted and the lease released, so the
// session starts here next time, and a session that came home has the runtime
// it left behind deleted. The client gets thread_stopped, naming the workspace
// whose runtime went or the error that kept it.
func (s *Service) StopSession(ctx context.Context, to requester, key sessionsdomain.ThreadKey) {
	stopped := threadStoppedFrame{Type: frameThreadStopped, ProjectDir: key.ProjectDir, ID: key.ConversationID}
	workspace, err := s.deleteRemote(ctx, key)
	stopped.Workspace = workspace
	if err != nil {
		logger.Warn("teleport could not delete the session's runtime on its workspace", "conversation_id", key.ConversationID, "error", err)
		stopped.Error = err.Error()
	}
	to.Deliver(encode(stopped))
}

// deleteRemote deletes the session's runtime on the remote workspace that
// owns it and releases the lease, or, for a session this daemon owns or nobody
// does, the runtime it left behind when it came home. It returns the workspace
// whose runtime went, "" when there was none.
func (s *Service) deleteRemote(ctx context.Context, key sessionsdomain.ThreadKey) (string, error) {
	lease, found, err := s.leases.GetLease(ctx, key.ConversationID)
	if err != nil {
		return "", describe(err, "reading the session's lease")
	}
	if !found || lease.Workspace == s.me {
		return s.deleteLeftBehind(ctx, key)
	}
	if err := s.deleteRuntime(ctx, lease.Workspace, key); err != nil {
		return "", err
	}
	if err := s.leases.ReleaseLease(ctx, key.ConversationID, lease.Workspace); err != nil {
		return "", describe(err, "releasing the session's lease")
	}
	return lease.Workspace, nil
}

// deleteLeftBehind deletes the runtime a session that came home left on the
// workspace it came from, returning that workspace, "" when none is remembered.
func (s *Service) deleteLeftBehind(ctx context.Context, key sessionsdomain.ThreadKey) (string, error) {
	workspace := s.runtimeLeftOn(key.ConversationID)
	if workspace == "" {
		return "", nil
	}
	if err := s.deleteRuntime(ctx, workspace, key); err != nil {
		return "", err
	}
	s.forgetRuntime(key.ConversationID)
	return workspace, nil
}

// deleteRuntime deletes the session's runtime on the named workspace.
func (s *Service) deleteRuntime(ctx context.Context, name string, key sessionsdomain.ThreadKey) error {
	workspace, ok := s.workspaces[name]
	if !ok {
		return fmt.Errorf("workspace %s is not registered in daemon.yaml", name)
	}
	if err := workspace.Delete(ctx, s.session(key)); err != nil {
		return describe(err, "deleting the session's runtime on %s", name)
	}
	return nil
}

// session names a thread the way checkpoints and leases do.
func (s *Service) session(key sessionsdomain.ThreadKey) agentdomain.Session {
	return agentdomain.Session{
		ProjectDir:     key.ProjectDir,
		ConversationID: key.ConversationID,
		Slug:           projectSlug(key.ProjectDir),
	}
}

// projectSlug is the stable name a project is restored under: its git remote
// as org-repo when it has one, else its directory name.
func projectSlug(projectDir string) string {
	if slug := projects.Slugify(filepath.Base(projectDir)); slug != "" {
		return slug
	}
	return "project"
}

// ownedTTL is how long this daemon's own lease rows stay live between
// heartbeats. A daemon that idles out on its own keeps them for that long.
func (s *Service) ownedTTL() time.Duration {
	if s.cfg.IdleExit > 0 {
		return s.cfg.IdleExit + leaseGrace
	}
	return ownedLeaseTTL
}

func (s *Service) workspaceDirFor(session agentdomain.Session) string {
	return filepath.Join(s.cfg.ProjectsRoot, session.Slug, session.ConversationID)
}

func (s *Service) remember(conversationID string, env map[string]string) {
	pairs := make([]string, 0, len(env))
	for key, value := range env {
		pairs = append(pairs, key+"="+value)
	}
	slices.Sort(pairs)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(pairs) == 0 {
		delete(s.credentials, conversationID)
		return
	}
	s.credentials[conversationID] = pairs
}

func (s *Service) credentialsFor(conversationID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.credentials[conversationID])
}

func runError(message string) []byte {
	return encode(map[string]string{"type": agui.EventTypeRunError, "message": message})
}

// describe wraps err with what was being done, keeping the chain for errors.Is.
func describe(err error, format string, args ...any) error {
	return fmt.Errorf(format+": %w", append(args, err)...)
}
