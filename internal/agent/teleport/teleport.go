package teleport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentinfra "github.com/inference-gateway/cli/internal/agent/infrastructure"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

// The teleport's time budgets: the whole saga, one peer reply, the quiesce of
// the source worker, and the cleanup of a failed target.
const (
	teleportTimeout = 30 * time.Minute
	replyTimeout    = 5 * time.Minute
	quiesceTimeout  = 2 * time.Minute
	discardTimeout  = time.Minute
	chunkBytes      = 4 << 20
)

// requester is the connection a teleport reports to.
type requester interface {
	Deliver(frame []byte)
}

// teleportRun is a saga in flight: how to cancel it and when it ended.
type teleportRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// startTeleport validates a teleport_session frame and runs the saga under a
// cancellable context registered by teleport id. A retry of a teleport still
// in flight waits for it, then no-ops through the precondition.
func (s *Service) startTeleport(to requester, f clientFrame) {
	if f.TeleportID == "" || f.ProjectDir == "" || f.ID == "" || f.Target == "" {
		to.Deliver(runError("teleport_session needs teleport_id, project_dir, id and target"))
		return
	}
	session := s.session(sessionsdomain.ThreadKey{ProjectDir: f.ProjectDir, ConversationID: f.ID})
	if err := session.Validate(); err != nil {
		refuseTeleport(to, f.TeleportID, err.Error())
		return
	}
	s.mu.Lock()
	if earlier, running := s.teleports[f.TeleportID]; running {
		s.mu.Unlock()
		<-earlier.done
		s.startTeleport(to, f)
		return
	}
	if s.conversations[f.ID] != "" {
		s.mu.Unlock()
		refuseTeleport(to, f.TeleportID, "a teleport of this session is already running")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), teleportTimeout)
	run := teleportRun{cancel: cancel, done: make(chan struct{})}
	s.teleports[f.TeleportID] = run
	s.conversations[f.ID] = f.TeleportID
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.teleports, f.TeleportID)
		delete(s.conversations, f.ID)
		s.mu.Unlock()
		close(run.done)
	}()
	req := agentdomain.TeleportRequest{
		TeleportID: f.TeleportID,
		Session:    session,
		Target:     f.Target,
		Files:      f.Files,
	}
	s.teleport(ctx, to, req)
}

func (s *Service) cancelTeleport(teleportID string) {
	s.mu.Lock()
	run := s.teleports[teleportID]
	s.mu.Unlock()
	if run.cancel != nil {
		run.cancel()
	}
}

// refuseTeleport answers a teleport request the service will not run.
func refuseTeleport(to requester, teleportID, reason string) {
	to.Deliver(encode(progressFrame{Type: frameTeleportProgress, TeleportProgress: agentdomain.TeleportProgress{
		TeleportID: teleportID, Stage: agentdomain.TeleportFailed, Message: reason,
	}}))
}

// teleport is the saga: precondition, provisioning, checkpointing, restoring,
// ready. Any failure before ready leaves the session here.
func (s *Service) teleport(ctx context.Context, to requester, req agentdomain.TeleportRequest) {
	key := sessionsdomain.ThreadKey{ProjectDir: req.Session.ProjectDir, ConversationID: req.Session.ConversationID}
	report := func(stage agentdomain.TeleportStage, message string) { s.report(to, req, stage, message) }
	fail := func(err error) { s.failTeleport(to, req, err) }
	if req.Target == s.me {
		s.teleportBack(ctx, to, req)
		return
	}

	workspace, ok := s.workspaces[req.Target]
	if !ok || workspace.Kind() == agentdomain.WorkspaceKindLocal {
		fail(fmt.Errorf("workspace %q is not a remote workspace registered in daemon.yaml", req.Target))
		return
	}
	if backend := s.cfg.LeaseBackend; backend == config.StorageTypeJsonl || backend == config.StorageTypeMemory {
		logger.Warn("teleport runs on per-machine lease storage - a crash mid-saga can leave both daemons believing they own the session, point storage.type at a shared backend to close the window", "backend", backend, "target", req.Target, "conversation_id", req.Session.ConversationID)
	}
	done, err := s.precondition(ctx, req)
	if err != nil {
		fail(err)
		return
	}
	if done != nil {
		report(agentdomain.TeleportReady, "the session already lives on "+req.Target)
		s.announce(to, key, req, *done, "", nil)
		return
	}

	report(agentdomain.TeleportProvisioning, "")
	endpoint, err := workspace.Ensure(ctx, req.Session)
	if err != nil {
		fail(describe(err, "provisioning %s", req.Target))
		return
	}
	defer endpoint.Release()
	teleported := false
	defer func() {
		if !teleported {
			s.discard(ctx, workspace, req)
		}
	}()
	frames := newPeerFrames()
	conn, info, err := s.dial.Dial(ctx, endpoint, frames)
	if err != nil {
		fail(err)
		return
	}
	defer conn.Close()
	if info.Workspace != req.Target {
		fail(fmt.Errorf("the daemon reached for %s identifies as %q", req.Target, info.Workspace))
		return
	}

	report(agentdomain.TeleportCheckpointing, "")
	defer s.registry.Settle(key)
	checkpoint, err := s.checkpoint(ctx, req, info, conn)
	if err != nil {
		fail(err)
		return
	}
	fingerprint, _, err := agentinfra.CheckoutState(ctx, req.Session.ProjectDir, s.excludes(req.Session.ProjectDir))
	if err != nil {
		logger.Warn("teleport could not fingerprint the checkout the session leaves", "conversation_id", req.Session.ConversationID, "error", err)
	}

	report(agentdomain.TeleportRestoring, "")
	workspaceDir, err := s.restore(ctx, conn, frames, req, checkpoint)
	if err != nil {
		_ = conn.Send(encode(abortFrame{Type: frameTeleportAbort, TeleportID: req.TeleportID}))
		fail(err)
		return
	}

	lease := agentdomain.Lease{
		ConversationID: req.Session.ConversationID, Workspace: req.Target, WorkspaceDir: workspaceDir,
		TeleportID: req.TeleportID, Until: time.Now().Add(s.entries[req.Target].EffectiveLeaseTTL()),
	}
	teleported = s.handOver(ctx, conn, to, req, lease, endpoint.Addr, checkpoint.Interrupts)
	if teleported && fingerprint != "" {
		s.rememberOrigin(req.Session.ConversationID, req.Session.ProjectDir, fingerprint)
	}
}

// discard removes what a failed teleport left on its target: the runtime it
// provisioned and any claim the target holds on the session, so the next
// teleport starts clean. It outlives a cancelled teleport.
func (s *Service) discard(ctx context.Context, workspace agentdomain.Workspace, req agentdomain.TeleportRequest) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()
	if err := workspace.Delete(ctx, req.Session); err != nil {
		logger.Warn("teleport could not delete the runtime a failed teleport left", "teleport_id", req.TeleportID, "target", req.Target, "error", err)
	}
	if err := s.leases.ReleaseLease(ctx, req.Session.ConversationID, req.Target); err != nil {
		logger.Warn("teleport could not release the target's claim after a failed teleport", "teleport_id", req.TeleportID, "target", req.Target, "error", err)
	}
}

// handOver writes the target's lease row and announces the teleport, or aborts
// the restore there when the row will not yield. It reports whether the
// session teleported.
func (s *Service) handOver(ctx context.Context, peer agentinfra.PeerConn, to requester, req agentdomain.TeleportRequest, lease agentdomain.Lease, addr string, interrupts json.RawMessage) bool {
	holder, ok, err := s.leases.ClaimLease(ctx, lease)
	if err == nil && !ok {
		err = fmt.Errorf("workspace %s holds the session's lease", holder.Workspace)
	}
	if err != nil {
		_ = peer.Send(encode(abortFrame{Type: frameTeleportAbort, TeleportID: req.TeleportID}))
		s.failTeleport(to, req, describe(err, "recording the new owner"))
		return false
	}
	s.report(to, req, agentdomain.TeleportReady, "")
	s.announce(to, sessionsdomain.ThreadKey{ProjectDir: req.Session.ProjectDir, ConversationID: req.Session.ConversationID}, req, lease, addr, interrupts)
	return true
}

// report hands the requester one progress frame of the teleport.
func (s *Service) report(to requester, req agentdomain.TeleportRequest, stage agentdomain.TeleportStage, message string) {
	to.Deliver(encode(progressFrame{Type: frameTeleportProgress, TeleportProgress: agentdomain.TeleportProgress{
		TeleportID: req.TeleportID, Stage: stage, Message: message,
	}}))
}

// failTeleport logs why the teleport failed and reports it to the requester.
func (s *Service) failTeleport(to requester, req agentdomain.TeleportRequest, err error) {
	logger.Warn("teleport failed", "teleport_id", req.TeleportID, "conversation_id", req.Session.ConversationID, "target", req.Target, "error", err)
	s.report(to, req, agentdomain.TeleportFailed, err.Error())
}

// precondition refuses a session another workspace owns, answers a completed
// teleport idempotently, and stamps this daemon's own row with the teleport
// id so the target's claim matches it.
func (s *Service) precondition(ctx context.Context, req agentdomain.TeleportRequest) (*agentdomain.Lease, error) {
	lease, found, err := s.leases.GetLease(ctx, req.Session.ConversationID)
	if err != nil {
		return nil, describe(err, "reading the session's lease")
	}
	if found && lease.Workspace == req.Target && lease.TeleportID == req.TeleportID {
		return &lease, nil
	}
	if found && lease.Workspace != s.me && lease.Live(time.Now()) {
		return nil, fmt.Errorf("session %s is owned by workspace %s", req.Session.ConversationID, lease.Workspace)
	}
	own := agentdomain.Lease{
		ConversationID: req.Session.ConversationID, Workspace: s.me, WorkspaceDir: req.Session.ProjectDir,
		TeleportID: req.TeleportID, Until: time.Now().Add(s.ownedTTL()),
	}
	if _, ok, err := s.leases.ClaimLease(ctx, own); err != nil || !ok {
		if err == nil {
			err = errors.New("another workspace claimed the session first")
		}
		return nil, describe(err, "claiming the session for the teleport")
	}
	return nil, nil
}

// checkpoint quiesces the source worker and captures the session: its
// conversation unless the target shares this daemon's storage, its open
// interrupts, its repository, its sealed credentials and the voice samples
// library when the target asks for it.
func (s *Service) checkpoint(ctx context.Context, req agentdomain.TeleportRequest, peer agentinfra.PeerInfo, conn agentinfra.PeerConn) (agentdomain.Checkpoint, error) {
	key := sessionsdomain.ThreadKey{ProjectDir: req.Session.ProjectDir, ConversationID: req.Session.ConversationID}
	quiesceCtx, cancel := context.WithTimeout(ctx, quiesceTimeout)
	defer cancel()
	interrupts, err := s.registry.Quiesce(quiesceCtx, key)
	if err != nil {
		return agentdomain.Checkpoint{}, describe(err, "quiescing the session")
	}
	exported, err := s.export(ctx, req.Session)
	if err != nil {
		return agentdomain.Checkpoint{}, err
	}
	checkpoint := agentdomain.Checkpoint{
		SchemaVersion: agentdomain.CheckpointSchemaVersion,
		Session:       req.Session,
		MessageCount:  exported.MessageCount,
		Digest:        exported.Digest,
		Interrupts:    interrupts,
	}
	if peer.StorageID == "" || peer.StorageID != s.cfg.StorageID {
		checkpoint.Conversation = encode(map[string]json.RawMessage{"entries": exported.Entries, "metadata": exported.Metadata})
	}
	checkpoint.Repository, err = agentinfra.PackRepository(ctx, req.Session.ProjectDir, req.Files, s.excludes(req.Session.ProjectDir))
	if err != nil {
		return agentdomain.Checkpoint{}, describe(err, "packing the repository")
	}
	checkpoint.SealedEnv, err = s.sealCredentials(req, conn)
	if err != nil {
		return agentdomain.Checkpoint{}, err
	}
	if s.entries[req.Target].ForwardVoiceSamples {
		checkpoint.VoiceSamples, err = agentinfra.PackVoiceSamples(s.cfg.VoiceSamplesDir)
		if err != nil {
			return agentdomain.Checkpoint{}, describe(err, "packing the voice samples")
		}
	}
	return checkpoint, nil
}

// export asks a worker in the project for the stored conversation.
func (s *Service) export(ctx context.Context, session agentdomain.Session) (exportedConversation, error) {
	ctx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	request := encode(map[string]string{"type": frameExportConversation, "project_dir": session.ProjectDir, "id": session.ConversationID})
	reply, err := s.registry.Request(ctx, request, frameConversationExport)
	if err != nil {
		return exportedConversation{}, describe(err, "exporting the conversation")
	}
	var exported exportedConversation
	if err := json.Unmarshal(reply, &exported); err != nil {
		return exportedConversation{}, describe(err, "decoding the exported conversation")
	}
	if exported.Error != "" {
		return exportedConversation{}, errors.New("exporting the conversation: " + exported.Error)
	}
	return exported, nil
}

// sealCredentials encrypts the environment the target's workers need to the
// peer's certificate, so it travels only to the daemon that presented it.
func (s *Service) sealCredentials(req agentdomain.TeleportRequest, conn agentinfra.PeerConn) ([]byte, error) {
	env := workerEnv(s.entries[req.Target])
	if len(env) == 0 {
		return nil, nil
	}
	certs := conn.PeerCertificates()
	if len(certs) == 0 {
		return nil, errors.New("forward_env needs a TLS connection to seal the credentials to")
	}
	sealed, err := agentinfra.SealEnv(certs[0], env, req.TeleportID)
	if err != nil {
		return nil, describe(err, "sealing the credentials")
	}
	return sealed, nil
}

// workerEnv is this daemon's forward_env values, from its environment or the
// auth file. An all-in-one workspace also gets the gateway_env values and has
// its workers run the gateway binary, which the operator turns off for the pod.
func workerEnv(entry config.WorkspaceEntry) map[string]string {
	names := entry.ForwardEnv
	if entry.Mode == config.WorkspaceModeAllInOne {
		names = slices.Concat(names, entry.GatewayEnv)
	}
	env, err := config.Credentials(names)
	if err != nil {
		logger.Warn("teleport forwards no keys from the auth file", "error", err)
	}
	if entry.Mode == config.WorkspaceModeAllInOne {
		env["INFER_GATEWAY_RUN"] = "true"
		env["INFER_GATEWAY_STANDALONE_BINARY"] = "true"
	}
	return env
}

// restore streams the checkpoint to the peer, waits for it to import, then
// resumes the conversation there and checks the snapshot matches.
func (s *Service) restore(ctx context.Context, conn agentinfra.PeerConn, frames *peerFrames, req agentdomain.TeleportRequest, checkpoint agentdomain.Checkpoint) (string, error) {
	if err := sendCheckpoint(conn, req.TeleportID, req.Target, checkpoint); err != nil {
		return "", err
	}
	replyCtx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	reply, err := frames.await(replyCtx, frameTeleportImported)
	if err != nil {
		return "", describe(err, "waiting for %s to restore the session", req.Target)
	}
	var imported importedFrame
	if err := json.Unmarshal(reply, &imported); err != nil {
		return "", describe(err, "reading %s's restore reply", req.Target)
	}
	if !imported.OK {
		return "", fmt.Errorf("%s refused the checkpoint: %s", req.Target, imported.Error)
	}
	if err := conn.Send(encode(s.resumeOn(imported.WorkspaceDir, req.Session))); err != nil {
		return "", describe(err, "resuming the conversation on %s", req.Target)
	}
	snapshotCtx, snapshotCancel := context.WithTimeout(ctx, replyTimeout)
	defer snapshotCancel()
	snapshot, err := frames.await(snapshotCtx, agui.EventTypeMessagesSnapshot)
	if err != nil {
		return "", describe(err, "waiting for the conversation to resume on %s", req.Target)
	}
	if digest := snapshotDigest(snapshot); digest != checkpoint.Digest {
		return "", fmt.Errorf("the conversation on %s renders to digest %s, not the checkpoint's %s", req.Target, digest, checkpoint.Digest)
	}
	return imported.WorkspaceDir, nil
}

// resumeOn is the frame that opens the session in workspaceDir of the target,
// carrying the portable options of its thread here.
func (s *Service) resumeOn(workspaceDir string, session agentdomain.Session) resumeFrame {
	frame := resumeFrame{Type: frameResumeConversation, ProjectDir: workspaceDir, ID: session.ConversationID}
	key := sessionsdomain.ThreadKey{ProjectDir: session.ProjectDir, ConversationID: session.ConversationID}
	frame.ThreadOptions = s.registry.Options(key).Portable()
	return frame
}

// sendCheckpoint streams a checkpoint to conn in chunks and closes it with the
// import frame naming the workspace it is meant for.
func sendCheckpoint(conn agentinfra.PeerConn, teleportID, workspace string, checkpoint agentdomain.Checkpoint) error {
	payload := encode(checkpoint)
	sum := sha256.Sum256(payload)
	chunks := 0
	for start := 0; start < len(payload); start += chunkBytes {
		end := min(start+chunkBytes, len(payload))
		if err := conn.Send(encode(chunkFrame{Type: frameTeleportChunk, TeleportID: teleportID, Seq: chunks, Data: payload[start:end]})); err != nil {
			return describe(err, "sending the checkpoint")
		}
		chunks++
	}
	if err := conn.Send(encode(importFrame{Type: frameTeleportImport, TeleportID: teleportID, Workspace: workspace, Chunks: chunks, SHA256: hex.EncodeToString(sum[:])})); err != nil {
		return describe(err, "sending the checkpoint")
	}
	return nil
}

// snapshotDigest fingerprints a MESSAGES_SNAPSHOT the way the worker does.
func snapshotDigest(frame []byte) string {
	var snapshot struct {
		Messages []agui.Message `json:"messages"`
	}
	_ = json.Unmarshal(frame, &snapshot)
	return agui.SnapshotDigest(snapshot.Messages)
}

// announce tells the requester and the thread's followers where the session
// lives now and which interrupts the teleport cancelled, and frees the thread's
// last run here from holding back this daemon's Sandbox retention. The thread
// settles first, so a client that runs it on the announcement reaches it there.
func (s *Service) announce(to requester, key sessionsdomain.ThreadKey, req agentdomain.TeleportRequest, lease agentdomain.Lease, addr string, interrupts json.RawMessage) {
	teleported := encode(sessionTeleportedFrame{Type: frameSessionTeleported, SessionTeleported: agentdomain.SessionTeleported{
		Session: req.Session, Workspace: lease.Workspace, Addr: addr, WorkspaceDir: lease.WorkspaceDir, CancelledInterrupts: interrupts,
	}})
	if s.registry != nil {
		s.registry.TeleportedAway(key)
		s.registry.Settle(key)
	}
	to.Deliver(teleported)
	if s.registry != nil {
		s.registry.Deliver(key, teleported)
	}
}
