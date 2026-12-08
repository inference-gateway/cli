# infer daemon

`infer daemon` is the long-lived hub every external system reaches the agent through. The desktop
app and the opentask extension connect to its AG-UI WebSocket binding, Telegram drives it in
process, `infer chat` and a standalone `infer headless` reach the user's browser through it,
`infer chat --web` opens the chat TUI in a browser tab it serves,
scheduled jobs and heartbeat wake-ups run inside it, and a peer agent can task it through its
A2A server. One daemon serves every project on the machine.

```text
desktop app ───────────┐
opentask extension ────┼── AG-UI WebSocket binding ──┐
infer chat / headless ─┘   (browser clients)         ├── infer daemon ── session workers
Telegram ──── in-process client of the registry ─────┘        │          (one per thread, AG-UI over stdio)
                                                              ├── scheduler and heartbeat
                                                              │   (one infer headless per job)
                                                              └── one log
```

## Subsystems

The daemon hosts whichever of these the config enables, and refuses to start when none is:

| Subsystem | Switch | Notes |
| --- | --- | --- |
| Channels | `channels.enabled` | Telegram today. See [Channels](channels.md) |
| Scheduler | `tools.schedule.enabled` | Skipped with `scheduler.backend: github`. See [Scheduling](scheduling.md) |
| Heartbeat | `heartbeat.enabled` | See [Heartbeat](heartbeat.md) |
| GitHub artifact poller | `scheduler.backend: github` and `artifacts.enabled` | Pulls finished workflow runs back into conversations |
| AG-UI binding | `daemon.binding.enabled`, else `browser_use.enabled` + `backend: extension` | Clients, peers, the HTTP routes |
| Workspaces | `daemon.workspaces` | Where sessions can be teleported to, see [Workspaces and teleports](#workspaces-and-teleports) |
| Rooms | The AG-UI binding | Groups of agents that answer posts in their own sessions, see [Rooms](#rooms) |
| A2A server | `a2a.server.enabled` | One `infer headless` per task, bearer token required. See [The A2A server](#the-a2a-server) |

Shutdown is `infer daemon stop`, SIGINT or SIGTERM. The daemon closes the binding and asks every session
worker to end its turn and clean up, and every scheduled, heartbeat or A2A run gets SIGTERM, so it stops its
own MCP servers, browser and background shells. Then it stops the poller, the A2A server, heartbeat,
scheduler and channels, each with a 30 second budget. A worker or run still going after 25 seconds is killed.

## The A2A server

With `a2a.server.enabled: true` the daemon serves this agent to peers over A2A. Every accepted task
runs as one `infer headless --prompt-only` subprocess in the daemon's working directory, in
`a2a.server.mode` (`standard` by default), and is bounded by `a2a.task.agent_mode_max_wait_seconds`
so a hung run cannot hold the one-at-a-time queue. The bearer token is required, and it is a
credential: set it through `INFER_A2A_SERVER_TOKEN` (for example from `.env`) rather than writing it
into `config.yaml`. Treat `mode: auto` as handing unrestricted bash to every holder of that token.

## The binding

The binding listens on `ws://127.0.0.1:<port>/ws`. Its switch, host, port, token and TLS live in
`~/.infer/daemon.yaml`, and `browser_use.extension` stays the fallback for the port and the token:

```yaml
# ~/.infer/daemon.yaml
binding:
  enabled: true
  host: 127.0.0.1
  port: 52789
  token: <shared secret>
  tls:
    mode: off
```

Env overrides follow the usual scheme: `INFER_DAEMON_BINDING_ENABLED`, `INFER_DAEMON_BINDING_HOST`,
`INFER_DAEMON_BINDING_PORT`, `INFER_DAEMON_BINDING_TOKEN`, `INFER_DAEMON_BINDING_TLS_MODE`. The wire
contract is the [Daemon Binding Protocol](browser-extension-protocol.md), and the events on it are the
[AG-UI output](ag-ui-output.md). The same listener serves generated images read-only at
`GET /artifacts/<project-slug>/<relative-path>`, and the socket answers `list_artifacts`, `write_download` and
`read_artifact` for a session's artifacts wherever the session runs. It also serves the
[web terminal](web-terminal.md) at `/terminal/`, where every browser tab runs an `infer chat --daemon` of this
daemon in a PTY, and a session's latest screen frame at `/screen/`, both authorized by the same token or client
certificate.

A binding on any host but loopback must serve TLS. `tls.mode` picks how:

| Mode | Server side | Who it trusts |
| --- | --- | --- |
| `off` | plain `ws://`, loopback only | the token |
| `files` | `cert_file` and `key_file` | the token, or client certificates signed by `ca_file` when `client_auth: true` |
| `ca` | a certificate the daemon's own CA issues (`~/.infer/daemon/pki/`) | client certificates from that CA, the token stays optional |

With `ca` the token may be empty, since every connection carries a verified certificate.
`infer workspaces list` and the `infer sessions` commands `teleport`, `run` and `stop` dial the local binding over
whichever mode it serves, with the token or, when it requires them, a client certificate.

The opentask extension cannot present a client certificate. So when the browser-use extension backend is on and
the binding requires client certificates (`ca`, or `files` with `client_auth: true`), the daemon also serves the
extension a plain `ws://127.0.0.1:<extension.port>/ws` authorized by `browser_use.extension.token`. That loopback
listener speaks the same handshake but serves none of the HTTP routes, so the terminal, the screen, the artifacts
and the A2A peer endpoint stay behind mutual TLS. Set `binding.port` to a port other than `extension.port` and
keep the extension token set, or the daemon refuses to start. Every other setup keeps the single listener.

An enabled binding with neither a token nor a client-certificate mode uses this machine's local token: the
daemon and its local clients share one generated into `~/.infer/daemon/binding.token`, readable only by its
owner, on first use. `infer chat --daemon` turns the binding on whatever `daemon.yaml` says, and a daemon a
client starts on demand serves it too, so daemon mode needs no `daemon.yaml` at all.

## Workspaces and teleports

A workspace is where a session's agent runs. This daemon is one, named by `workspace` (default the
hostname), and `daemon.yaml` registers the others:

```yaml
# ~/.infer/daemon.yaml
workspace: laptop
projects_root: ~/.infer/projects
idle_exit: 0s
away_exit: 1m
max_artifact_mb: 1024
max_download_mb: 10
workspaces:
  - name: laptop
    kind: local
  - name: k8s-dev
    kind: kubernetes
    context: k3d-infer-workspaces
    namespace: infer-workspaces
    image: ghcr.io/inference-gateway/cli:latest
    storage: 5Gi
    idle_ttl: 2h
    away_ttl: 1m
    retention: 168h
    mode: standard
    gateway_env:
      - ANTHROPIC_API_KEY
    forward_env:
      - GITHUB_TOKEN
  - name: workstation
    kind: daemon
    address: workstation.lan:52789
    token: ${WORKSTATION_TOKEN}
    tls:
      ca_file: ~/.infer/daemon/workstation-ca.crt
```

- `kind: daemon` is a standalone `infer daemon` reached over TLS. `tls.ca_file` pins its certificate,
  without one the system roots verify it, and `tls.cert_file` with `tls.key_file` present a client
  certificate when it requires one. Its `workspace` must match the entry's `name`.
- `protocol` is how this daemon dials the workspace's daemon, on either kind: `agui` (the default) rides
  the AG-UI WebSocket binding, `a2a` carries the same teleport vocabulary over A2A JSON-RPC on the same
  listener, see the [A2A peer endpoint](browser-extension-protocol.md#a2a-peer-endpoint). A workspace
  that serves nothing over its chosen protocol fails a teleport at the provisioning stage, before it
  creates anything.
- `kind: kubernetes` creates one [Inference Gateway operator](https://github.com/inference-gateway/operator)
  `Orchestrator` per session in `namespace`, with `runtime: Sandbox`. The operator runs `image` as an
  `infer daemon` in an agent-sandbox `Sandbox`, with its binding on the pod network. The Sandbox keeps a
  `workspace` and a `state` volume of `storage` each, so a session survives its pod. This daemon's CA
  issues the pod's server certificate and a client certificate into a Secret the Orchestrator owns, and
  the pod daemon's binding requires them. The pod daemon idles out after `idle_ttl`, or after `away_ttl`
  once its session teleported away with no client attached, the operator suspends the Orchestrator, and
  the next teleport resumes it. `env` is the pod daemon's non-secret environment, such as the agent's
  model. `address` replaces the port-forward when an Ingress or Gateway exposes the pods. It may name each
  session: `{{.Orchestrator}}` in it expands to the session's Orchestrator name, and a fixed `address` keeps
  reaching one host for every session. `binding_service.annotations` and `binding_service.labels` land as
  given on each session's binding Service, with `{{.Orchestrator}}` expanded in the values, for a controller
  that acts on Service metadata such as a VPN operator. The CLI ships no such keys, and `binding_service`
  needs the operator v0.33.0 or later. See [sessions on the VPN](#sessions-on-the-vpn).
- `mode` says where a Kubernetes workspace runs the gateway its agents call, and `gateway_env` names the
  variables that gateway gets, such as provider keys. A teleport resolves them like the local gateway does:
  this daemon's environment first, then `~/.infer/auth.yaml`.
  - `standard` (the default) deploys one operator `Gateway` per workspace beside its sessions and points
    every pod at it. Each teleport writes the `gateway_env` values into the gateway's Secret, so the keys
    never enter the agent's pod and the agent cannot read them into its context. A variable this daemon
    resolves no value for keeps the value an earlier teleport wrote, and a changed value rolls the gateway. Every
    session's Orchestrator owns the Gateway and its Secret, so both go with the last session. Each Orchestrator
    links the Gateway by `spec.gateway.ref`, so the operator runs it with no pod while every session is suspended.
    The next teleport or turn resumes the session and waits for the gateway to serve again. Without
    `gateway_env` no gateway is deployed, and the pod calls whatever `INFER_GATEWAY_URL` names.
    The Gateway serves its Audio API when the workspace's `env` turns on a tool that needs it:
    `INFER_TEXT_TO_SPEECH_ENABLED`, `INFER_TEXT_TO_MUSIC_ENABLED` or `INFER_TEXT_TO_SFX_ENABLED`. Workspaces on
    one cluster share its Gateway, so one of them is enough. The Gateway then gets `spec.audio.enabled` and a
    memory limit of 16Gi, because its local speech engine held 11.5 GiB with two sentences at once when
    measured. This needs an operator newer than v0.36.0, which has no `spec.audio` - it ignores the setting
    and speech answers 404. The engine's 1.4 GB of models is downloaded again each time the Gateway comes back
    from having no pod. Likewise the Gateway serves its Transcriptions API, `spec.transcriptions.enabled`, when a
    workspace's `env` turns on `INFER_TRANSCRIBE_ENABLED` or `INFER_SPEECH_TO_TEXT_ENABLED`. That needs operator
    v0.39.0 or newer, and the CLI refuses to create the workspace on an older one.
  - `all-in-one` deploys nothing beside the pod. A teleport seals the `gateway_env` values with
    `forward_env`, and the pod's workers run the gateway binary on `127.0.0.1:8080` themselves. It costs one
    pod less, but the keys sit in the agent's environment.
- The cluster needs the operator v0.29.0 or later, agent-sandbox, and the Gateway API CRDs the operator
  requires. Install agent-sandbox first, because the operator looks for it only when it starts. A teleport
  to a cluster without the operator fails before it creates anything:
  `the Inference Gateway operator is not installed in the cluster of workspace <name>`. Your kubeconfig
  user needs `get`, `list`, `create`, `patch` and `delete` on `orchestrators.core.inference-gateway.com`,
  `get`, `create` and `update` on `gateways.core.inference-gateway.com` and `get` on `deployments` in
  `standard` mode, `get`, `create`, `update`, `patch` and `delete` on `secrets`, and `create` on
  `pods/portforward`. The operator only deploys a `Gateway` in a namespace its `WATCH_NAMESPACE_SELECTOR`
  matches, `inference-gateway.com/managed=true` by default, so label the workspace's namespace for
  `standard` mode. A teleport waits for the gateway to serve before it restores the session.
- `retention` has the operator delete a suspended Orchestrator, its Sandbox, volumes and Secret once it
  sat suspended that long. It only starts when every agent on the pod is done: its last run finished
  without waiting on an approval or a question, or its session teleported away. A run still going keeps
  the pod up, and a run that waits on the user or ended in an error keeps the Orchestrator until
  `infer sessions stop` deletes it. Resuming
  the Orchestrator clears the countdown. The pod daemon leaves its verdict as the pod's termination
  message (`agents-done=true`), and a pod that ran nothing reports not done. Without a `retention` a
  suspended Orchestrator stays until the session is stopped. A relay never recreates an Orchestrator its
  retention deleted: the session falls back to this machine's copy once its lease lapsed.
- `forward_env` names variables of this daemon's environment or `~/.infer/auth.yaml` that a teleport seals
  to the target's certificate for its workers, such as a token the agent pushes with. They never land in
  a Kubernetes object, but the agent can read them, so provider keys belong under `gateway_env`. The pod
  daemon keeps them in memory, so a pod that idled out gets them again with the next teleport.
- `forward_voice_samples: true` carries this machine's voice samples library, the WAV files at the top of
  `~/.infer/voice/samples`, with every teleport to the workspace. They land in the target's own library,
  where `TextToSpeech` finds a `voice_sample` by its bare name. A sample of the same name is replaced and
  the target's other samples stay. A library over 64 MiB fails the teleport. A teleport back carries none.
  See [Text-to-Speech](text-to-speech.md).
- `secrets` names Secrets in the workspace's `namespace`. The pod daemon gets every key of each as a
  variable through a `secretKeyRef`, so its workers and the `${VAR}`s of its
  [`mcp.yaml`](mcp-integration.md) see them. The values stay in the cluster and never pass
  through this machine, unlike `forward_env`. The keys are read when a session's Orchestrator is created,
  and a rotated value reaches the next pod start. A missing Secret fails the teleport before anything is
  created. Give each agent its own workspace to give it its own credentials:

  ```yaml
  workspaces:
    - name: code-reviewer
      kind: kubernetes
      namespace: agents
      image: ghcr.io/inference-gateway/cli:latest
      secrets:
        - code-reviewer-credentials
    - name: release-manager
      kind: kubernetes
      namespace: agents
      image: ghcr.io/inference-gateway/cli:latest
      secrets:
        - release-manager-credentials
  ```

  ```bash
  kubectl -n agents create secret generic code-reviewer-credentials \
    --from-literal=AGENTMAIL_API_KEY=am_us_...
  ```

- `mcp_servers` names hosted servers of this machine's `~/.infer/mcp.yaml` that the pod daemon gets. Each
  one goes into the session's Orchestrator with its name, URL, headers, `include_tools`, `exclude_tools`
  and `timeout`, and the operator renders it into the pod's [`mcp.yaml`](mcp-integration.md). So the pod
  gets the same tools of a server as this machine, and a `timeout` of 0 or less stays unset. The headers
  are forwarded as written, so a `${AGENTMAIL_API_KEY}` stays a reference the pod expands from its
  `secrets`. A header that holds a value rather than a `${VAR}` reference is refused, so no secret is
  written into the cluster. A container server (`run: true`) or a name `mcp.yaml` lacks fails the teleport
  before the Orchestrator is created.
  The servers are read when a session's Orchestrator is created, so running sessions keep theirs. It needs
  operator v0.34.0 or newer, which takes tool filters and a timeout, and an infer image of v0.248.0 or
  newer, which reads `url` and `headers`. A server with no filter and no timeout also runs on operator
  v0.33.0:

  ```yaml
  # ~/.infer/mcp.yaml
  servers:
    - name: agentmail
      enabled: true
      url: https://mcp.agentmail.to/mcp
      headers:
        x-api-key: ${AGENTMAIL_API_KEY}
  ```

  ```yaml
  # ~/.infer/daemon.yaml
  workspaces:
    - name: code-reviewer
      kind: kubernetes
      namespace: agents
      image: ghcr.io/inference-gateway/cli:latest
      secrets:
        - code-reviewer-credentials
      mcp_servers:
        - agentmail
  ```

- `volumes` mounts PersistentVolumeClaims that already exist in the workspace's namespace into every session's
  pod. A session's own `storage` starts empty and `user_data` runs again on every boot, so a volume is how an
  app is installed once, or how sessions share content:

  ```yaml
  workspaces:
    - name: ubuntu-desktop
      kind: kubernetes
      namespace: infer-workspaces
      image: ghcr.io/inference-gateway/computer:latest
      volumes:
        - name: resolve
          claim: davinci-resolve
          mount_path: /opt/resolve
        - name: footage
          claim: raw-footage
          mount_path: /mnt/footage
          read_only: true
  ```

  Each entry needs a `name`, unique in the workspace, the `claim` to mount and an absolute `mount_path`.
  `read_only: true` is for content an agent copies into `/workspace` before it changes it, so the original
  stays as it is. The claim is created and filled outside the session, and a session never creates or deletes
  it - stopping the session or its `retention` leaves the claim and its data in place. The operator refuses a
  `mount_path` that is, or lies under, a path it mounts itself: `/workspace`, `/home/infer/.infer/projects` and
  `/var/lib/cloud/seed/nocloud`. A claim that does not exist leaves the pod unscheduled, and the session's
  Orchestrator then reports the scheduler's reason. A `ReadWriteOnce` claim is shared by pods on one node only,
  so sessions on several nodes need a `ReadWriteMany` or `ReadOnlyMany` claim. Like `user_data`, the list is
  fixed when the session's Orchestrator is created, so a change reaches the sessions teleported after it. It
  needs operator v0.36.0 or later.
- `resources` says how much CPU and memory a session's pod asks the cluster for and may use at most. Without
  it a pod runs on the cluster's defaults, which suits a chat and starves heavier work such as rendering video:

  ```yaml
  workspaces:
    - name: ubuntu-desktop
      kind: kubernetes
      namespace: infer-workspaces
      image: ghcr.io/inference-gateway/computer:latest
      resources:
        requests:
          cpu: "2"
          memory: 4Gi
        limits:
          cpu: "8"
          memory: 12Gi
  ```

  `requests` and `limits` each map a resource name to a Kubernetes quantity, such as `500m`, `2` or `4Gi`. The
  names are the cluster's own, so beside `cpu` and `memory` a limit can name a resource a device plugin offers,
  such as a GPU. A value that is not a quantity, or a request above its limit, fails the teleport with the
  workspace and the key in the message, before anything is created. A pod that exceeds its memory limit is
  killed and restarted by the cluster, and one at its CPU limit is slowed down. The block is fixed when the
  session's Orchestrator is created, so a change reaches the sessions teleported after it and a running pod
  keeps what it started with.
- `user_data` is a [cloud-init](https://cloudinit.readthedocs.io/) user-data script the pod runs as root
  when it boots, before the daemon starts, the way a cloud VM runs it - for example to install a browser on
  the [computer image](computer-use.md). It must start with `#!`, as `#cloud-config` is not supported yet. It
  is the one value in `daemon.yaml` whose `$VAR` references are never expanded, as they belong to the shell
  that runs the script. It lands in the session's Secret under the key `userdata`, never in the Orchestrator, and the operator mounts
  it at cloud-init's NoCloud seed path, `/var/lib/cloud/seed/nocloud/user-data`. The pod then boots in a user
  namespace, so its root is never root on the node. Like an instance's user-data it is fixed when the
  session's Orchestrator is created, and it runs again on every boot of the pod, as each boot starts from the
  image. It needs operator v0.35.0 or newer and nodes with user-namespace support (Kubernetes 1.36+,
  containerd 2.0+, Linux 6.3+):

  ```yaml
  # ~/.infer/daemon.yaml
  workspaces:
    - name: ubuntu-desktop
      kind: kubernetes
      namespace: agents
      image: ghcr.io/inference-gateway/computer:latest
      user_data: |
        #!/bin/sh
        set -e
        apt-get update
        apt-get install -y --no-install-recommends gimp
  ```

- `projects_root` is where a daemon restores teleported projects: `<root>/<project slug>/<conversation id>`.
- `idle_exit` stops a daemon that had no thread and no client for that long. Zero keeps it running,
  except for a daemon a client starts on demand, which stops after 30 minutes. Pod daemons get `idle_ttl`.
- `away_exit` (default `1m`) stops a daemon sooner, once every session that teleported to it left again
  and it had no thread and no client for that long. It only shortens `idle_exit`, never stops a daemon
  without one, and `0` turns it off. Pod daemons get `away_ttl` (default `1m`), so set `away_ttl` to
  `idle_ttl` to keep a pod up for the full `idle_ttl` after its session left.
- `max_artifact_mb` (default `1024`) caps a session artifact a client reads - the desktop app's
  **Artifacts** menu or the chat TUI. The file goes out whole in one frame, base64 encoded, so a client
  must accept frames a third larger. A larger file answers an error naming its size. The daemon of the
  workspace that owns the session decides, so for a pod set `INFER_DAEMON_MAX_ARTIFACT_MB` in its `env`.
- `max_download_mb` (default `10`) caps a file a client writes into a session computer's
  `~/.infer/artifacts/downloads/` with `write_download`, such as a file dropped onto the desktop app's
  computer tile. The daemon the client talks to refuses a larger file before relaying it, and the owning
  workspace checks its own cap again, so for a pod set `INFER_DAEMON_MAX_DOWNLOAD_MB` in its `env` too.

A teleport sends a session to another workspace between turns: the source daemon interrupts an open run, stops the worker so
storage is flushed, exports the conversation unless both daemons share a storage backend, bundles the
project's `HEAD` with a patch of the uncommitted and untracked changes (minus what `sandbox.yaml`
denies), the files the request lists and the voice samples a workspace with `forward_voice_samples` asks
for, and streams that checkpoint to the target. The target restores
it, imports the conversation through a worker in the new workspace dir, claims the session's lease and
answers `resume_conversation` with a snapshot the source checks against the checkpoint before it
reports `ready`. From then on the session lives on the target: clients that resume through the source
are relayed there, a client that reaches a daemon-kind workspace resumes there directly, and killing the
source does not stop the target.

The restored clone keeps the source's `origin`, minus any credentials an http(s) URL embeds, so the agent
on the target can push to the same remote. Credentials never travel in that URL, so forward a token
through `forward_env` instead.

Ownership is a lease stored next to the conversations: `workspace`, `workspace_dir`, `teleport_id` and when
it lapses. A worker starts only on a session this daemon owns or nobody does, relays to the owner
otherwise, and reclaims a lapsed lease whose owner cannot be reached. The owner renews its lease every
30 seconds while a worker runs, a relaying daemon refreshes its own row for the owner for the
workspace's `lease_ttl`, and a teleport is a compare-and-swap keyed by `teleport_id`, so a retry is a
no-op once it succeeded. With `storage.type` jsonl the leases are machine-local
(`~/.infer/leases.json`), with a shared Postgres or Redis every daemon sees them. The wire frames are in
the [Daemon Binding Protocol](browser-extension-protocol.md#workspaces), and a workspace whose entry names
`protocol: a2a` carries them over JSON-RPC instead ([A2A peer endpoint](browser-extension-protocol.md#a2a-peer-endpoint)).

Two daemons that teleport sessions between them should point `storage.type` at a backend they share -
Postgres, Redis or D1. On jsonl or memory each machine keeps its own lease rows, so the one-owner
guarantee holds only through the source daemon's final claim and a crash mid-teleport can leave both
daemons believing they own the session. A teleport on a per-machine backend still runs, with a warning
in the daemon's log.

`infer sessions` drives this from a shell:

```bash
infer workspaces list                              # who is reachable
infer sessions teleport <session-id> --to k8s-dev      # teleport a session, follow the stages
infer sessions run <session-id> "continue please"      # one turn through the daemon, wherever it runs
infer sessions stop <session-id>                       # stop the agent and delete its remote runtime, also one it left
```

`infer artifacts` moves files to and from the computer a session runs on, through the same binding:

```bash
infer artifacts list <session-id>                      # the session's artifacts and its computer's uploads/
infer artifacts pull <session-id> report.pdf           # save it under ~/.infer/artifacts/downloads/ here
infer artifacts push <session-id> ./report.pdf         # send it to ~/.infer/artifacts/downloads/ on the computer
```

A teleport starts on the daemon that owns the session. A daemon that only relays a session refuses to
teleport it with `session <id> is owned by workspace <name>`, with one exception: it brings back a session
that left it. `infer sessions teleport <session-id> --to <this daemon>` asks the owner to quiesce the
worker and pack the conversation and the repository, and streams that checkpoint back over the connection
the daemon opened. The repository lands on the checkout the session left: the pod's commits fast-forward its
branch, then the pod's uncommitted patch and untracked files apply.

A teleport back lands only while the checkout is clean or unchanged since the session left, which the daemon
fingerprints into `~/.infer/daemon/origins/` when a session teleports away. A changed checkout is refused with
`changed since the session left it`, so stash those changes (`git stash -u`), teleport back, then
`git stash pop`. The checkout's own changes wait in a stash until the landing, the lease and the
conversation import all succeed, and any failure undoes all three, so the session stays with its owner.
Untracked files the sandbox policy denies are never touched. A pod that runs an infer too old to send
sessions back fails the teleport within 15 seconds.

The remote runtime stays behind for a while. A pod daemon whose session left, with no client attached,
idles out after `away_ttl` and reports its agents done, so the operator suspends the Orchestrator and
starts its `retention`. Teleporting the session to that workspace again before the retention runs out
resumes the Orchestrator with its volumes. The daemon remembers the workspace a session came home from in
`~/.infer/daemon/runtimes/`, so `infer sessions stop <session-id>` deletes that runtime at once.

### Compute

Clusters and standalone machines live in `~/.infer/compute.yaml`, apart from any daemon. Each one is written
down once, however many workspaces run on it, and a workspace names its compute with `compute`:

```yaml
# ~/.infer/compute.yaml
clusters:
  - name: k3d-agents
    context: k3d-agents
    namespace: agents
    gateway_env:
      - ANTHROPIC_API_KEY
machines:
  - name: workstation
    address: workstation.lan:52789
    token: ${WORKSTATION_TOKEN}
    tls:
      ca_file: ~/.infer/daemon/workstation-ca.crt
```

```yaml
# ~/.infer/daemon.yaml
workspaces:
  - name: code-reviewer
    compute: k3d-agents
    image: ghcr.io/inference-gateway/cli:latest
    secrets:
      - code-reviewer-credentials
  - name: release-manager
    compute: k3d-agents
    image: ghcr.io/inference-gateway/cli:latest
    secrets:
      - release-manager-credentials
  - name: build-box
    compute: workstation
```

- A cluster holds `kubeconfig`, `context`, `namespace`, `mode` and `gateway_env`. Every workspace on it
  shares its namespace, because an Orchestrator only references a Gateway in its own namespace. A
  standard-mode cluster deploys one Gateway and one credentials Secret for all of its workspaces,
  labelled `inference-gateway.com/compute`, and the last session to go takes them along.
- A machine holds `address`, `token` and `tls`, the connection of a `kind: daemon` workspace.
- A workspace on compute keeps what describes the computer itself, such as `image`, `storage`, `idle_ttl`,
  `env`, `forward_env`, `forward_voice_samples`, `secrets`, `mcp_servers`, `user_data`, `volumes`, `resources`
  and `protocol`. Its kind
  follows from its compute. Setting `kind`, or a
  key its compute sets, fails at startup, and so does naming compute that `compute.yaml` does not define.
- `compute.yaml` is read from the home directory only. A project's `.infer/compute.yaml` is ignored,
  because clusters and machines belong to the user, not to a project.
- A workspace that carries its own connection keeps working as before, with a Gateway of its own.
  `infer workspaces list` shows the compute each workspace runs on.
- `infer compute clusters` and `infer compute machines` add, list, check and remove them. See the
  [commands reference](commands-reference.md#infer-compute).

### Daemons on other machines

A VPN such as [Tailscale](https://tailscale.com/) gives two machines network identity and encryption, so
the daemons need no identity system of their own. On the remote machine, keep the binding on loopback
with a token and let [Tailscale Serve](https://tailscale.com/kb/1242/tailscale-serve) publish it under
the machine's `*.ts.net` name with a certificate the system roots trust:

```bash
tailscale serve --bg --https=443 http://127.0.0.1:52789
```

Register it with that name and no `tls`:

```yaml
  - name: workstation
    kind: daemon
    address: workstation.example.ts.net:443
    token: ${WORKSTATION_TOKEN}
```

A grant in the tailnet policy decides which machines reach it. `forward_env` needs the remote daemon to
serve TLS itself: a teleport seals the variables to the certificate the peer presents,
and behind Serve the key of that certificate belongs to Tailscale, not to the daemon.

To keep `forward_env`, let the remote daemon terminate TLS itself on its VPN address. With
[NetBird](https://netbird.io/), set `binding.host` to the NetBird address only, serve `tls.mode: files` with an
ECDSA P-256 certificate for its NetBird name (sealing needs an ECDSA key), and let a NetBird policy admit only the
laptop's group to the binding port. With `client_auth: true` and a `ca_file`, the binding also requires a client
certificate from that CA, which replaces the token. The laptop registers it by that name, pins the CA and presents its
client certificate:

```yaml
  - name: workstation
    kind: daemon
    address: workstation.netbird.internal:52789
    tls:
      ca_file: ~/.infer/daemon/workstation-ca.crt
      cert_file: ~/.infer/daemon/laptop.crt
      key_file: ~/.infer/daemon/laptop.key
    forward_env:
      - GITHUB_TOKEN
```

`tls.mode: ca` does not fit two machines: its certificate names only the workspace, the hostname and
`localhost`, and it requires client certificates from that daemon's own CA. The
[kubernetes-session-teleport-netbird](../examples/kubernetes-session-teleport-netbird/) example runs both daemons as
NetBird peers on k3d against a self-hosted NetBird, and shows what an attacker on the wire and on the overlay gets.
[kubernetes-session-teleport-headscale](../examples/kubernetes-session-teleport-headscale/) does the same on a
self-hosted [Headscale](https://github.com/juanfont/headscale) tailnet, with a tailnet policy in place of the NetBird
policies, or with `TAILNET=tailscale` on your own Tailscale account, your machine as the local daemon.

The workers on the remote daemon call its gateway with that daemon's config and environment. When that gateway
requires mutual TLS, give the daemon `gateway.tls` with the CA and a client certificate
([configuration reference](configuration-reference.md#gateway-settings)). The example runs mTLS on that hop too.

### Sessions on the VPN

A `kind: kubernetes` workspace can dial each session on the overlay instead of port-forwarding through the kube
API, when a VPN operator in the cluster puts the session's pod or its binding Service there. The workspace knows
no VPN: `binding_service` carries whatever that operator reads, and `address` names the session with
`{{.Orchestrator}}`. The dial still pins this daemon's CA and verifies the Orchestrator name, which the pod's
certificate carries, so the overlay name needs no certificate of its own. The kube API stays in use for the
Orchestrator's lifecycle.

With the [Tailscale Kubernetes operator](https://tailscale.com/kb/1236/kubernetes-operator), annotating the
binding Service makes each session a tailnet device named after its Orchestrator:

```yaml
  - name: k8s-dev
    kind: kubernetes
    context: build-cluster
    namespace: infer-workspaces
    image: ghcr.io/inference-gateway/cli:latest
    address: "{{.Orchestrator}}.example.ts.net:52789"
    binding_service:
      annotations:
        tailscale.com/expose: "true"
        tailscale.com/hostname: "{{.Orchestrator}}"
    gateway_env:
      - ANTHROPIC_API_KEY
```

With [NetBird](https://docs.netbird.io/how-to/kubernetes-operator), the operator selects pods, not Services, so
`binding_service` stays empty. A `SidecarProfile` whose `podSelector` matches `inference-gateway.com/workspace: k8s-dev`
injects a peer into every session's pod, since Sandbox pods carry the Orchestrator's labels. The peer takes the
pod's hostname as its DNS name, so set `address` to the name your NetBird setup assigns to that pod:

```yaml
  - name: k8s-dev
    kind: kubernetes
    context: k3d-infer-netbird
    namespace: infer-workspaces
    image: ghcr.io/inference-gateway/cli:latest
    address: "{{.Orchestrator}}.netbird.internal:52789"
    gateway_env:
      - ANTHROPIC_API_KEY
```

A policy on the overlay decides which machines reach the binding port. `infer workspaces list` still reports
the workspace through the kube API, and a teleport fails if the overlay name does not resolve.

## Rooms

The daemon hosts the rooms of `rooms.yaml` behind the binding. It routes each post, delivers it to every
member it reaches as that member's next turn on the member's own session, logs the answers, and streams the
room to the clients that follow it. Each member is a client of its session's thread, the way a channel chat
is, so the thread registry, the lease relay and the idle reaping apply unchanged. A member that waits on an
approval waits in its own session, which any client can follow to decide it. See [Rooms](rooms.md) and the
[room frames](browser-extension-protocol.md#rooms).

## Session workers

A thread is a project dir plus a conversation id. The daemon runs each thread in its own worker,
`infer headless --serve --require-approval --session-id <id>`, started in the project dir so the
project's `.infer/` config, storage, skills and sandbox apply. Thread options a client sends on
`new_session` or `resume_conversation` (model, mode, system prompt, custom instructions, sandbox
directories, max turns) become the worker's flags and `INFER_` env.

Those options stay for the worker's life. A client switches the thread's
[main agent](subagents.md#switching-the-main-agent) with `select_agent` instead: the daemon resolves
the agent and the running worker applies it from the next turn, keeping its system prompt and tool
definitions so the prompt cache holds.

Workers speak the binding's vocabulary on stdio, so the daemon relays frames without translating
them. A client that deletes a conversation sends `stop_thread`, which stops its worker at once and
deletes the session's runtime on the remote workspace that owns it. A worker
nobody follows stops 30 seconds after the turn comes back to the user with no run
open, no reply pending and no background job still running. A worker that exits mid-turn ends its run
with `RUN_ERROR` for every client of the thread, and the next `run_agent_input` starts a new one.

A tool call that needs approval suspends the worker's run on an interrupt until a client resumes it. The
worker sets no deadline of its own, whatever `tools.safety.approval_timeout` says, so a room member's call or
a followed chat's waits until someone decides it. A suspended thread nobody follows stops after the idle
limit, and at least 5 minutes.

A worker's headless subagents are threads too: the worker opens
`subagent-<parent id>-<child id>` over the binding as a client, so the daemon runs the subagent in
a worker of its own and the desktop can follow it live. Without a configured binding the worker
spawns the subagent itself instead.

A thread whose session another workspace owns gets no local worker: the daemon relays its frames to the
owning workspace's daemon instead, see [Workspaces and teleports](#workspaces-and-teleports).

Scheduled jobs and heartbeat wake-ups do not use workers. Each runs as a one-shot `infer headless`
inside the daemon, one process per run, and no client follows it.

## The chat TUI: infer chat --daemon

`infer chat --daemon`, or `chat.daemon: true` (`INFER_CHAT_DAEMON`), runs the chat TUI as a client of the
local daemon instead of its own agent loop. Every turn runs on the daemon's thread for the project, in a
worker on this machine or relayed to the workspace that owns the session, so the TUI follows a session
wherever it lives and the session keeps running when the TUI exits. The exit line prints how to come back:
`infer chat --daemon --session-id <id>` reattaches from any machine whose daemon reaches the owner, and an
approval or a question left open is asked again on reattach. The in-process chat stays the default.

A fresh session opens the model picker unless `agent.model` is set, and a reattached one keeps its model.
The status bar shows where the session runs: `⌂ laptop` on this machine's daemon, `⇄ k8s-dev` on another
workspace, `⇢ k8s-dev` while it teleports and `· offline` while the daemon is unreachable, which the TUI
reconnects to with backoff. A chat that joins a daemon built from other code than itself, such as one left
running from before a `go run` or an upgrade, says so once with the daemon's pid and keeps working, since what
its own build changed on the daemon's side is missing there until `infer daemon stop` and a restart. Both the
status bar and the `/workspaces` picker name the peer protocol the workspace
serves next to its name, like `⇄ k8s-dev (a2a)`. Selecting that indicator, `/workspaces`, or `/teleport` without a target opens
a picker of every workspace with its reachability and details, and `enter` teleports the session there.
`/teleport <workspace> [file...]` teleports it directly, carrying the files git does not track. A teleport is
refused while a turn runs, `esc` cancels a running one, and from a remote workspace the session teleports
only back to this machine.

| Feature | In a daemon chat |
| --- | --- |
| Turns, streaming, reasoning and tool cards | Run on the worker |
| Approvals, questions, plan approval, `esc`, the queue, model switch, agent mode, pasted images, skills | Run on the worker |
| `!cmd` and `!!Tool(...)` | Run on the worker as a turn of their own. One typed during a turn waits for it, and `esc` stops it |
| Custom shortcuts such as `/git push` | Run in the TUI on this machine wherever the session runs, and the worker keeps their output |
| `/new`, `/clear`, `ctrl+n` | Start a new thread on this machine's daemon |
| `/conversations` | Lists the sessions where the current one runs, with the workspace each one runs on now |
| `@file` | Inlines this machine's file on a local session. On a remote one `@` lists no files and the reference goes to the agent's workspace |
| `/diff`, `/explorer`, the git branch label | Read this machine's checkout, so they are off while the session runs on another workspace |
| `/compact` | Off, the worker compacts the session itself at `compact.auto_at` |
| `/effort` | Off, the worker's config sets the reasoning effort |
| `/tasks` | Lists and cancels the background jobs the session's worker runs |
| `ctrl+b` and rewinding or editing the history | Off, the conversation and its commands live on the worker |
| Snippet shortcuts such as `/git commit` and the `/diff` commit key | Ask the session's model on the worker |
| Next-step suggestions | Off, the TUI runs no model of its own |
| `/copy`, `/context`, `/cost`, `/help`, `/theme`, `/stats`, `/traces`, `/tools`, `/agents`, `#issue` | Work in the TUI |

An unavailable feature says why in the status line. The TUI's `INFER_` overrides reach the worker only as its
model and agent mode, and `!cmd` runs in the daemon's environment, not this shell's. Shortcut output, such as that of
`/git push` or `/cost`, reaches the worker as a note, so the model sees it and it stays when the TUI reloads the
conversation the worker stored. A pod image older than the daemon may lack the richer interrupts, tool progress,
plan approval, snippet shortcuts and notes, and cannot send a session back.

## Starting it

Run it in the foreground from the directory whose config it should load:

```bash
infer daemon
```

With `browser_use.backend: extension`, `infer chat` and a one-shot `infer headless` start the daemon
on demand on their first browser tool call when nothing listens on the binding's port, and the Agent
tool and `infer chat --daemon` do the same for their threads. A daemon started this way runs in the
background with the starting process's config, in a session of its own, so it and the threads it runs
survive closing the terminal. It stops after 30 minutes with no thread and no client, unless
`idle_exit` sets its own idle time. `infer daemon --idle-exit <duration>` gives a daemon you start by
hand the same fallback.

A daemon starts its session workers from its own binary, so it stops once that binary is gone, as a
`go run` build is when its run ends. The next client then starts one from its own binary, and the
sessions resume where they left off.

The pid file is `~/.infer/run/daemon.pid`, and the daemon holds an OS lock on it while it runs. A
second `infer daemon` exits with `daemon already running (pid N)` while that lock is held, also when
two start at once, and a file a crashed daemon left behind is taken over.

`infer daemon stop` stops it. It sends SIGTERM to the pid the lock vouches for, waits for the shutdown above,
and kills the daemon if it still runs after a minute. A pid file no daemon holds is left alone, since its pid
may name another process by now. Windows has no SIGTERM, so there the daemon is killed, and its session
workers still clean up as their stdin closes.

## Logs

Everything lands in `~/.infer/logs/daemon-<date>.log` (`logging.dir` moves the directory). Session
workers and one-shot job runs log JSON to stderr and keep no file of their own: the daemon collects
their stderr into its log, each line tagged with `project_dir`, `conversation_id` and `worker_pid`.
Client connects and disconnects, and the browser extension's attach and detach, are logged there too.
