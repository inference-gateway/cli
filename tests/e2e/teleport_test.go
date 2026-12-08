//go:build e2e

package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	require "github.com/stretchr/testify/require"

	uuid "github.com/google/uuid"
)

// peerCA writes a CA, and a server certificate for loopback signed by it,
// into dir, and returns the file paths plus the client TLS config that trusts
// the CA.
func peerCA(t *testing.T, dir string) (certFile, keyFile, caFile string, client *tls.Config) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "e2e ca"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caCert, _ := x509.ParseCertificate(caDER)

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "peer"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caCert, &serverKey.PublicKey, caKey)
	require.NoError(t, err)
	serverKeyDER, err := x509.MarshalECPrivateKey(serverKey)
	require.NoError(t, err)

	write := func(name, typ string, der []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0600))
		return path
	}
	certFile = write("server.crt", "CERTIFICATE", serverDER)
	keyFile = write("server.key", "EC PRIVATE KEY", serverKeyDER)
	caFile = write("ca.crt", "CERTIFICATE", caDER)
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return certFile, keyFile, caFile, &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13}
}

// gitProject makes a project dir a git checkout with one commit, which a
// teleport needs to bundle.
func gitProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("teleport me\n"), 0644))
	for _, args := range [][]string{
		{"init", "--quiet", "-b", "main"}, {"config", "user.email", "e2e@example.com"}, {"config", "user.name", "e2e"},
		{"config", "commit.gpgsign", "false"}, {"add", "."}, {"commit", "--quiet", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}
	return dir
}

// peers starts daemon A, which registers daemon B as a workspace of kind
// daemon, and daemon B, which serves its binding over TLS as workspace "b".
func peers(t *testing.T) (a, b *daemonProc, projectsRoot string) {
	return peersOver(t, "")
}

// peersOver is peers whose workspace entry on A picks a peer protocol, a2a to
// carry the teleport and its relay over the A2A JSON-RPC peer endpoint.
func peersOver(t *testing.T, protocol string) (a, b *daemonProc, projectsRoot string) {
	t.Helper()
	entry := ""
	if protocol != "" {
		entry = "    protocol: " + protocol + "\n"
	}
	return peersIn(t, t.TempDir(), t.TempDir(), entry)
}

// peersIn is peers with a home of the caller's choosing for each daemon, entry
// as further lines of A's workspace entry for B, and env for both daemons.
func peersIn(t *testing.T, homeA, homeB, entry string, env ...string) (a, b *daemonProc, projectsRoot string) {
	t.Helper()
	certFile, keyFile, caFile, clientTLS := peerCA(t, homeB)
	projectsRoot = filepath.Join(homeB, "projects")
	b = startDaemonWithTLS(t, homeB, clientTLS, append([]string{
		"INFER_DAEMON_WORKSPACE=b",
		"INFER_DAEMON_PROJECTS_ROOT=" + projectsRoot,
		"INFER_DAEMON_BINDING_TLS_MODE=files",
		"INFER_DAEMON_BINDING_TLS_CERT_FILE=" + certFile,
		"INFER_DAEMON_BINDING_TLS_KEY_FILE=" + keyFile,
	}, env...)...)
	daemonYAML := fmt.Sprintf(`workspace: a
workspaces:
  - name: b
    kind: daemon
%s    address: 127.0.0.1:%d
    token: %s
    lease_ttl: 1h
    tls:
      ca_file: %s
`, entry, b.port, daemonToken, caFile)
	require.NoError(t, os.MkdirAll(filepath.Join(homeA, ".infer"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(homeA, ".infer", "daemon.yaml"), []byte(daemonYAML), 0644))
	a = startDaemon(t, homeA, env...)
	return a, b, projectsRoot
}

func startDaemonWithTLS(t *testing.T, home string, clientTLS *tls.Config, extraEnv ...string) *daemonProc {
	t.Helper()
	d := startDaemon(t, home, extraEnv...)
	d.tls = clientTLS
	return d
}

// teleport asks daemon A to teleport the thread and collects the progress stages
// through ready or failed.
func teleport(c *daemonClient, project, threadID, target, teleportID string) []string {
	c.t.Helper()
	c.send(map[string]any{"type": "teleport_session", "teleport_id": teleportID, "project_dir": project, "id": threadID, "target": target})
	var stages []string
	for {
		frame := c.next("teleport_progress")
		stage, _ := frame["stage"].(string)
		stages = append(stages, stage)
		if stage == "ready" || stage == "failed" {
			if stage == "failed" {
				c.t.Logf("teleport failed: %v", frame["message"])
			}
			return stages
		}
	}
}

func TestTeleportSendsASessionToAnotherDaemon(t *testing.T) {
	teleportRoundTrip(t, "")
}

// TestTeleportSendsASessionOverA2A rides the same saga over the A2A JSON-RPC
// peer endpoint, since the workspace entry picks protocol a2a: a dial that
// cannot serve it fails the provisioning stage before anything else.
func TestTeleportSendsASessionOverA2A(t *testing.T) {
	teleportRoundTrip(t, "a2a")
}

// teleportRoundTrip opens a session at home, teleports it to the peer, follows
// it through the relay and the peer's own binding, and retires the daemon it
// left.
func teleportRoundTrip(t *testing.T, protocol string) {
	a, b, projectsRoot := peersOver(t, protocol)
	project := gitProject(t)
	desktop := dialDaemon(t, a, "desktop")
	threadID := openThread(desktop, project, "auto")
	require.NoError(t, os.WriteFile(filepath.Join(project, "notes.txt"), []byte("uncommitted\n"), 0644))

	teleportID := uuid.NewString()
	stages := teleport(desktop, project, threadID, "b", teleportID)
	require.Equal(t, []string{"provisioning", "checkpointing", "restoring", "ready"}, stages, "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)
	teleported := desktop.next("session_teleported")
	require.Equal(t, "b", teleported["workspace"])
	workspaceDir, _ := teleported["workspace_dir"].(string)
	require.True(t, filepath.HasPrefix(workspaceDir, projectsRoot), "workspace dir %q is not under %q", workspaceDir, projectsRoot)
	require.FileExists(t, filepath.Join(workspaceDir, "notes.txt"), "the uncommitted file must travel with the repository")

	require.Equal(t, []string{"ready"}, teleport(desktop, project, threadID, "b", teleportID), "a retry of the same teleport is a no-op")

	relay := dialDaemon(t, a, "desktop")
	relay.send(map[string]any{"type": "resume_conversation", "project_dir": project, "id": threadID})
	require.True(t, snapshotContains(relay.next("MESSAGES_SNAPSHOT"), "Hello! How can I help?"), "daemon A must relay the teleported session")
	relay.say("say hello again")
	events := relay.run()
	require.Equal(t, "RUN_FINISHED", events[len(events)-1]["type"], "events: %v\ndaemon A:\n%s\ndaemon B:\n%s", events, a.output, b.output)

	direct := dialDaemon(t, b, "desktop")
	direct.send(map[string]any{"type": "resume_conversation", "project_dir": workspaceDir, "id": threadID})
	snapshot := direct.next("MESSAGES_SNAPSHOT")
	require.True(t, snapshotContains(snapshot, "Hello! How can I help?"), "daemon B must hold the conversation")
	messages, _ := snapshot["messages"].([]any)
	require.GreaterOrEqual(t, len(messages), 4, "the turn run through the relay must be on daemon B: %v", snapshot)

	require.NoError(t, a.stop(t))
	direct.say("say hello")
	events = direct.run()
	require.Equal(t, "RUN_FINISHED", events[len(events)-1]["type"], "daemon B must keep serving after daemon A is gone: %v", events)
}

// TestTeleportedSessionTakesADownloadInItsWorkspace teleports a session and
// writes a file into it through daemon A: the file lands in daemon B's
// downloads folder, the computer the session now runs on.
func TestTeleportedSessionTakesADownloadInItsWorkspace(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	a, b, _ := peersIn(t, homeA, homeB, "")
	project := gitProject(t)
	desktop := dialDaemon(t, a, "desktop")
	threadID := openThread(desktop, project, "auto")
	stages := teleport(desktop, project, threadID, "b", uuid.NewString())
	require.Equal(t, []string{"provisioning", "checkpointing", "restoring", "ready"}, stages, "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)

	data := base64.StdEncoding.EncodeToString([]byte("pdf-bytes"))
	desktop.send(map[string]any{"type": "write_download", "project_dir": project, "id": threadID, "name": "report.pdf", "data": data})
	written := desktop.next("download_written")
	require.Nil(t, written["error"], "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)
	want := filepath.Join(homeB, ".infer", "artifacts", "downloads", "report.pdf")
	require.Equal(t, want, written["path"], "the file must land on the computer the session runs on")
	require.Equal(t, float64(9), written["size"])
	landed, err := os.ReadFile(want)
	require.NoError(t, err)
	require.Equal(t, "pdf-bytes", string(landed))
	require.NoFileExists(t, filepath.Join(homeA, ".infer", "artifacts", "downloads", "report.pdf"), "the file must not land at home")
}

// TestTeleportCarriesTheVoiceSamplesToAWorkspaceThatAsksForThem teleports a
// session from a home with a voice samples library: the samples land in the
// target's own library only when its workspace entry forwards them.
func TestTeleportCarriesTheVoiceSamplesToAWorkspaceThatAsksForThem(t *testing.T) {
	library := filepath.Join(".infer", "voice", "samples")
	tests := []struct {
		name    string
		entry   string
		arrives bool
	}{
		{"forwarded", "    forward_voice_samples: true\n", true},
		{"not forwarded", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			homeA, homeB := t.TempDir(), t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(homeA, library), 0755))
			require.NoError(t, os.WriteFile(filepath.Join(homeA, library, "mine.wav"), []byte("my voice"), 0644))
			require.NoError(t, os.WriteFile(filepath.Join(homeA, library, "notes.txt"), []byte("not a sample"), 0644))
			a, b, _ := peersIn(t, homeA, homeB, tt.entry)
			project := gitProject(t)
			desktop := dialDaemon(t, a, "desktop")
			threadID := openThread(desktop, project, "auto")

			stages := teleport(desktop, project, threadID, "b", uuid.NewString())
			require.Equal(t, []string{"provisioning", "checkpointing", "restoring", "ready"}, stages, "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)

			arrived := filepath.Join(homeB, library, "mine.wav")
			if !tt.arrives {
				require.NoFileExists(t, arrived, "the samples must stay at home unless the workspace asks for them")
				return
			}
			sample, err := os.ReadFile(arrived)
			require.NoError(t, err, "the sample must land in the target's library")
			require.Equal(t, "my voice", string(sample))
			require.NoFileExists(t, filepath.Join(homeB, library, "notes.txt"), "only WAV files travel")
		})
	}
}

func TestTeleportFailuresLeaveTheSessionAtHome(t *testing.T) {
	a, _, _ := peers(t)
	project := gitProject(t)
	desktop := dialDaemon(t, a, "desktop")
	threadID := openThread(desktop, project, "auto")

	stages := teleport(desktop, project, threadID, "nowhere", uuid.NewString())
	require.Equal(t, []string{"failed"}, stages)

	desktop.say("say hello again")
	events := desktop.run()
	require.Equal(t, "RUN_FINISHED", events[len(events)-1]["type"], "the session must still run at home: %v", events)
}

func TestListWorkspacesReportsReachability(t *testing.T) {
	home := t.TempDir()
	deadPort := freePort(t)
	_, _, caFile, _ := peerCA(t, home)
	daemonYAML := fmt.Sprintf(`workspace: a
workspaces:
  - name: ghost
    kind: daemon
    address: 127.0.0.1:%d
    token: x
    tls:
      ca_file: %s
`, deadPort, caFile)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".infer"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".infer", "daemon.yaml"), []byte(daemonYAML), 0644))
	d := startDaemon(t, home)
	client := dialDaemon(t, d, "desktop")

	client.send(map[string]any{"type": "list_workspaces"})
	workspaces, _ := client.next("workspaces")["workspaces"].([]any)
	require.Len(t, workspaces, 2, "daemon output:\n%s", d.output)
	local := workspaces[0].(map[string]any)
	require.Equal(t, "a", local["name"])
	require.Equal(t, true, local["reachable"])
	ghost := workspaces[1].(map[string]any)
	require.Equal(t, "ghost", ghost["name"])
	require.Equal(t, false, ghost["reachable"])
	require.NotEmpty(t, ghost["error"], "an unreachable workspace is reported, not hidden")
}

// TestTeleportKeepsTheAgentsOfTheHomeASessionLeft switches a teleported
// session to an agent only its home knows: the daemon that holds the agent's
// file resolves the switch, and the workspace's daemon applies it as resolved.
func TestTeleportKeepsTheAgentsOfTheHomeASessionLeft(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	agents := filepath.Join(homeA, ".infer", "agents")
	require.NoError(t, os.MkdirAll(agents, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "mia.md"), []byte("---\nname: mia\ndescription: Edits footage on its own computer\n---\n\nYou are mia.\n"), 0644))
	a, b, _ := peersIn(t, homeA, homeB, "")
	project := gitProject(t)
	desktop := dialDaemon(t, a, "desktop")
	threadID := openThread(desktop, project, "auto")
	stages := teleport(desktop, project, threadID, "b", uuid.NewString())
	require.Equal(t, []string{"provisioning", "checkpointing", "restoring", "ready"}, stages, "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)

	relay := dialDaemon(t, a, "desktop")
	relay.send(map[string]any{"type": "resume_conversation", "project_dir": project, "id": threadID})
	relay.next("MESSAGES_SNAPSHOT")
	relay.send(map[string]any{"type": "select_agent", "agent": "mia", "project_dir": project})

	reply := relay.next("agent")
	require.Empty(t, reply["error"], "the switch must not be resolved again on daemon B, which has no agent files\ndaemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)
	require.Equal(t, "mia", reply["agent"])
}

// inferArtifacts runs one `infer artifacts` command against daemon d, as a
// shell on d's machine would, and returns its output and exit code.
func inferArtifacts(t *testing.T, d *daemonProc, home, project string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(binPath, append([]string{"artifacts", "--project-dir", project}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"INFER_BROWSER_USE_ENABLED=true",
		"INFER_BROWSER_USE_BACKEND=extension",
		"INFER_BROWSER_USE_EXTENSION_PORT="+strconv.Itoa(d.port),
		"INFER_BROWSER_USE_EXTENSION_TOKEN="+daemonToken,
	)
	out, err := cmd.CombinedOutput()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else {
		require.NoError(t, err, "output:\n%s", out)
	}
	return string(out), code
}

// TestArtifactsCommandsReachATeleportedSession pushes a file to a teleported
// session's computer from a shell at home, lists it back next to a staged
// upload there, and pulls the upload home.
func TestArtifactsCommandsReachATeleportedSession(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	a, b, _ := peersIn(t, homeA, homeB, "")
	project := gitProject(t)
	desktop := dialDaemon(t, a, "desktop")
	threadID := openThread(desktop, project, "auto")
	stages := teleport(desktop, project, threadID, "b", uuid.NewString())
	require.Equal(t, []string{"provisioning", "checkpointing", "restoring", "ready"}, stages, "daemon A output:\n%s\ndaemon B output:\n%s", a.output, b.output)

	report := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(report, []byte("pdf-bytes"), 0644))
	out, code := inferArtifacts(t, a, homeA, project, "push", threadID, report)
	require.Equal(t, 0, code, out)
	landed := filepath.Join(homeB, ".infer", "artifacts", "downloads", "report.pdf")
	require.Contains(t, out, landed)
	require.FileExists(t, landed)

	uploads := filepath.Join(homeB, ".infer", "artifacts", "uploads")
	require.NoError(t, os.MkdirAll(uploads, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(uploads, "handoff.csv"), []byte("a,b"), 0644))
	out, code = inferArtifacts(t, a, homeA, project, "list", threadID, "--format", "json")
	require.Equal(t, 0, code, out)
	require.Contains(t, out, `"name": "handoff.csv"`)

	out, code = inferArtifacts(t, a, homeA, project, "pull", threadID, "handoff.csv")
	require.Equal(t, 0, code, out)
	pulled := filepath.Join(homeA, ".infer", "artifacts", "downloads", "handoff.csv")
	require.Contains(t, out, pulled)
	data, err := os.ReadFile(pulled)
	require.NoError(t, err)
	require.Equal(t, "a,b", string(data))

	out, code = inferArtifacts(t, a, homeA, project, "push", threadID, report)
	require.Equal(t, 0, code, out)
	require.FileExists(t, filepath.Join(homeB, ".infer", "artifacts", "downloads", "report-2.pdf"), "a second push must not overwrite")
}
