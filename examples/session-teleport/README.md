# Session teleport: teleport a daemon session to a Kubernetes workspace

Teleport a running `infer daemon` session from your laptop to a Kubernetes sandbox and pick it up from any
client. The worker process never teleports: the daemon checkpoints the conversation and the project's git
state, a pod running the same `infer` image as a daemon restores them, ownership teleports with a lease, and
every client keeps talking to its own daemon, which relays the thread to the pod. Closing the laptop does
not stop the pod.

The cluster is a local [k3d](https://k3d.io/) cluster on k3s v1.37.1, declared in `Cluster.yaml` and created by
[ctlptl](https://github.com/tilt-dev/ctlptl), running the
[Inference Gateway operator](https://github.com/inference-gateway/operator) on top of the
[agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox) controller. Every session gets an
`Orchestrator` with `runtime: Sandbox`: a stable pod with two persistent volumes (the workspace and the
conversation store) that the operator suspends when the pod daemon idles out and the next teleport resumes.
Both workspaces authenticate the pod with mTLS from the daemon's own CA: `k8s-dev` runs the plain image,
`k8s-desktop` adds a Linux desktop of its own.

Everything runs against the built-in mock model, so no API key is needed. See [infer daemon](../../docs/daemon.md#workspaces-and-teleports)
for the workspace model and the [Daemon Binding Protocol](../../docs/browser-extension-protocol.md#workspaces)
for the wire frames.

## Prerequisites

- [ctlptl](https://github.com/tilt-dev/ctlptl) and [k3d](https://k3d.io/) v5 (ctlptl drives k3d)
- [kubectl](https://kubernetes.io/docs/tasks/tools/)
- [docker](https://docs.docker.com/get-docker/) (k3d runs on it, `task image:import` builds with it)
- [task](https://taskfile.dev/) and Go 1.27: the tasks build `infer` at the repository root before they run it (`INFER=<path>` overrides it)

## Layout

| File | Purpose |
| --- | --- |
| `Cluster.yaml` | The ctlptl cluster: k3d `infer-workspaces` with one agent node, pinned to k3s v1.37.1 |
| `daemon.yaml` | The laptop daemon's config: the binding and the `k8s-dev`, `k8s-cloud`, `k8s-desktop` and `k8s-mcp` workspaces |
| `mcp.yaml` | The laptop's MCP servers: the demo server the `k8s-mcp` pods get, its key a `${DEMO_MCP_KEY}` reference |
| `desktop/` | The `k8s-desktop` image: Xvfb, Chromium and ffmpeg on the infer image, the browse scenario and the artifact upload hook |
| `k8s/demo-mcp.yaml` | The demo MCP server from `examples/mcp` and the Secret holding the key the `k8s-mcp` pods send it |
| `k8s/rustfs.yaml` | RustFS, the S3-compatible store the desktop's artifacts are uploaded to, with a 2Gi volume |
| `k8s/namespace.yaml` | The `infer-workspaces` namespace. The pods need no ServiceAccount, the operator parks them |
| `Taskfile.yml` | Every step below |
| `.home/` | Created by the tasks: a throwaway `HOME` with `compute.yaml`, the daemon config and the demo project |

The tasks run the daemon under `.home/` as `HOME`, so your own `~/.infer` stays untouched.

## The cluster, written down once

The workspaces in `daemon.yaml` repeat neither the kube context nor the namespace. `task compute`, which
`task home` runs before it copies `daemon.yaml`, registers the cluster in `.home/.infer/compute.yaml` and checks it:

```bash
infer compute clusters add k3d --context k3d-infer-workspaces --namespace infer-workspaces
infer compute clusters add k3d-cloud --context k3d-infer-workspaces --namespace infer-workspaces \
  --mode standard --gateway-env OLLAMA_CLOUD_API_KEY
infer compute clusters status
```

```text
NAME       NAMESPACE         REACHABLE  KUBERNETES     SESSIONS  DETAILS
k3d        infer-workspaces  true       v1.37.1+k3s1   0
k3d-cloud  infer-workspaces  true       v1.37.1+k3s1   0
```

Each workspace then names one with `compute: k3d`, and only `k8s-cloud` names `k3d-cloud`, because the gateway
mode and its `gateway_env` belong to the compute entry, not to the workspace. Run `task compute` again after
`task cluster:create` to see the cluster reachable.

## Quick start: the daemon CA workspace

```bash
# 1. The cluster, agent-sandbox, the Inference Gateway operator and the workspace namespace
task cluster:create

# 2. The infer image built from this checkout, imported into the cluster
task image:import

# 3. The image on every node, before any session asks for it
task oci:pull

# 4. In its own shell: the laptop daemon (binding on 127.0.0.1:52790, clear of a daemon of your own on 52789)
task daemon:start

# 5. In another shell: create a conversation, teleport it, continue it on the pod
task demo
```

`task oci:pull` runs `infer workspaces oci pull k8s-dev`. It applies a DaemonSet that runs `k8s-dev`'s image
asleep on every node and prints each node's state as it changes, until every node pulled the image or failed:

```text
k3d-infer-workspaces-server-0    scheduling
k3d-infer-workspaces-agent-0     scheduling
k3d-infer-workspaces-server-0    pulling
k3d-infer-workspaces-agent-0     pulling
k3d-infer-workspaces-server-0    pulled
k3d-infer-workspaces-agent-0     pulled
```

The imported `:local` image is already on the nodes, so here the pull settles at once. Against a registry image it
is what spares the first teleport the wait. The DaemonSet stays, so the next tag is pulled before a session asks
for it.

The workspaces run `ghcr.io/inference-gateway/cli:local`, the image `task image:import` builds from this
checkout. Teleport shipped in v0.239.0, so the local build exists to put your own changes on the pod. Run
`task image:import` again after every change you want there.

`task demo` prints the workspaces first, then the teleport's stages, the Orchestrator and its pod, and the
reply of a turn that ran on the pod:

```text
NAME         KIND        REACHABLE  DETAILS
laptop       local       true       storage=jsonl version=...
k8s-cloud    kubernetes  true       image=ghcr.io/inference-gateway/cli:local ...
k8s-desktop  kubernetes  true       image=infer-desktop:local ...
k8s-dev      kubernetes  true       image=ghcr.io/inference-gateway/cli:local kubernetes=v1.37.1+k3s1 namespace=infer-workspaces orchestrators=0
provisioning
checkpointing
restoring
ready
session now lives on k8s-dev in /workspace/project/<conversation id>
NAME                                                         RUNTIME   READY   AGENTS   MCPS   AGE
orchestrator.core.inference-gateway.com/infer-7eb7f642fa3d   Sandbox   true                    12s
Hello! How can I help?
```

What each step proved:

- `provisioning` checked that the cluster serves Orchestrators, created a Secret with the pod's server
  certificate, its client certificate and a binding token issued by the laptop daemon's CA
  (`.home/.infer/daemon/pki/`), created the `Orchestrator` from the workspace entry, waited for the operator to
  report it `Ready` and opened a port-forward to the pod's binding.
- `checkpointing` stopped the laptop worker, exported the conversation through a worker in the project and
  packed the project's `HEAD` plus its uncommitted and untracked changes.
- `restoring` streamed the checkpoint to the pod daemon over mTLS, which cloned the bundle into
  `/workspace/project/<conversation id>`, imported the conversation through a worker there, claimed the
  lease, and answered `resume_conversation` with a snapshot the laptop checked against the checkpoint.
- `infer sessions run` sent a turn to the laptop daemon, which relayed it to the pod. The reply came from a
  worker running in the pod.

Look around:

```bash
# The conversation and the workspace dir on the pod
POD=$(kubectl -n infer-workspaces get pods -o jsonpath='{.items[0].metadata.name}')
kubectl -n infer-workspaces exec $POD -- sh -c 'ls /workspace/project/*/ && ls /home/infer/.infer/projects/*/conversations'

# A second teleport of the same session is refused: k8s-dev owns it now
HOME=$PWD/.home ../../infer sessions teleport <session id> --to k8s-desktop --project-dir $PWD/.home/project

# Stop the laptop daemon (Ctrl+C in its shell), start it again, and the session is still on the pod
task daemon:start
HOME=$PWD/.home ../../infer sessions run <session id> "and again" --project-dir $PWD/.home/project
```

After `idle_ttl` (30 minutes in `daemon.yaml`) with no client and no run, the pod daemon exits and the operator
suspends its Orchestrator: `kubectl -n infer-workspaces get orchestrators` shows `READY false`, its `Ready`
condition says `SandboxSuspended`, the pod is gone and the two volumes stay. The next `infer sessions run` or
teleport sets `spec.sandbox.operatingMode` back to `Running`, waits for the new pod and reattaches the volumes.

The pod only idles out when no run is open, so an agent you sent off keeps working with the laptop closed.
The pod daemon leaves whether every agent is done as its termination message, and only then does the
suspension start the workspace's `retention` (24 hours in `daemon.yaml`): the operator then deletes the
Orchestrator with its Sandbox, volumes and Secret, unless a run or a teleport resumed it first. An agent that
waits on an approval or a question, or whose last run failed, is not done, and its Orchestrator stays.
`kubectl -n infer-workspaces get sandbox -o yaml` shows the countdown as `spec.shutdownTime` and the verdict as
the `inference-gateway.com/agents-done` annotation. To delete a session's Orchestrator now, whatever its state:

```bash
HOME=$PWD/.home ../../infer sessions stop <session id> --project-dir $PWD/.home/project
```

`stop` releases the lease too, so the session continues from the laptop's copy, as it was before the teleport.
After a session teleported home, `stop` deletes the Orchestrator it left behind on the workspace it came from.

## A computer of its own: the desktop workspace

The `k8s-desktop` workspace gives the session a Linux desktop inside its pod. The `desktop/` image adds Xvfb,
Chromium and ffmpeg to the infer image, and its entrypoint starts display `:99` with Chromium on it
before the pod daemon. `INFER_COMPUTER_USE_ENABLED` in the workspace's `env` registers the `Computer` tool for the
pod's workers, so after the teleport the agent drives the pod's screen, never your laptop's.

```bash
# 1. Build the desktop image and import it into the cluster
task desktop:image

# 2. With the laptop daemon running: teleport a fresh conversation to the desktop and ask it to browse
task demo TARGET=k8s-desktop PROMPT="browse to example.com"

# 3. Save what the pod's screen shows to .home/desktop.png
task desktop:screenshot
```

The mock model plays `desktop/scenarios.yaml`: it starts a screen recording, then takes a screenshot, clicks
into the browser, presses `ctrl+l`, types the URL and presses `enter`, each a `Computer` call that runs in the
pod, and stops the recording. The reply is
`I opened https://example.com in the browser on my own desktop and recorded it.` and `.home/desktop.png`
shows Chromium on example.com. The recording is an artifact, see the next section. With a real model, drop
`INFER_GATEWAY_MOCK_SCENARIOS` and the agent picks the steps from its own
screenshots, so choose a vision model. The desktop lives as long as the pod: a suspended Orchestrator comes back
with a fresh display and browser, and only the workspace dir and the conversation persist.

## MCP servers for the pod: the mcp workspace

The `k8s-mcp` workspace gives its pods the `demo-server` of the laptop's `mcp.yaml` through `mcp_servers`.
The server's header is written as `x-api-key: ${DEMO_MCP_KEY}`, and the laptop forwards it as written into
the session's Orchestrator. The pod expands the reference from `DEMO_MCP_KEY`, which the workspace's
`secrets` give it from the `demo-mcp-credentials` Secret, so the key never passes through the laptop. The
laptop's own chats leave the server off (`enabled: false`), since only the cluster reaches it. Its
`include_tools` reaches the pod too, so the agent there gets `get_time` and `calculate` and none of the
server's file and environment tools. This needs operator v0.34.0 or newer.

```bash
# 1. Install an operator that renders hosted MCP servers
task operator:install OPERATOR_VERSION=v0.34.0

# 2. Deploy the demo MCP server and the Secret with its key
task mcp:install

# 3. With the laptop daemon running: teleport a fresh conversation to the mcp workspace
task demo TARGET=k8s-mcp

# 4. Ask the pod which MCP servers it connected
task mcp:status
```

`infer mcp status` in the pod lists `demo-server` as connected with its four tools. The Orchestrator carries
the header as `${DEMO_MCP_KEY}`, never the key:

```bash
kubectl --context k3d-infer-workspaces -n infer-workspaces get orchestrators -l inference-gateway.com/workspace=k8s-mcp \
  -o jsonpath='{.items[*].spec.mcp}'
```

## From the chat TUI: infer chat --daemon

`infer chat --daemon` drives the same sessions from the chat TUI. The laptop daemon runs every turn, so the
chat follows the session wherever it teleports and the session keeps running when the TUI closes. The status bar
shows where it runs: `⌂ laptop` here, `⇄ k8s-desktop` on the pod, `⇢ k8s-desktop` while it teleports.

```bash
# 1. With the desktop image imported (task desktop:image): the chat, which starts the laptop daemon when none runs
task chat
```

In the chat:

1. Send `say hello`. The turn runs on a worker of the laptop daemon.
2. Press `↓` to reach the status bar, `→` to the `⌂ laptop` indicator and `enter`, or type `/workspaces`.
   The picker lists every workspace with its reachability and details and marks `laptop` with `● here`.
3. Pick `k8s-desktop` and press `enter`, or type `/teleport k8s-desktop`. The status line counts the four
   stages, `provisioning`, `checkpointing`, `restoring` and `ready`, and the indicator turns into `⇄ k8s-desktop`.
4. Send `browse to example.com`. The turn runs in the pod, and `task desktop:screenshot` in another shell saves
   its screen to `.home/desktop.png`.
5. Quit with `/exit`. The session keeps running on the pod, and the exit line prints its id. Come back to it
   with `task chat -- --session-id <id>`, which runs `infer chat --daemon --session-id <id>` with the demo `HOME`.
6. Bring it home with `/teleport laptop`, or `laptop` in the picker. The pod packs the session, its commits
   fast-forward the checkout in `.home/project`, and its uncommitted and untracked files land there too.
   The pod daemon does not wait out `idle_ttl` once the session left: after `away_ttl` (a minute in
   `daemon.yaml`) with no client attached it exits with its agents done, so the operator suspends the
   Orchestrator and starts its `retention`. Teleport the session there again before the retention runs out
   and the Orchestrator resumes with its volumes. `infer sessions stop <id>` deletes it at once.

Teleporting back lands only while the checkout is clean or unchanged since the session left, so stash your own
changes first (`git stash -u`, then `git stash pop` afterwards).

## Artifacts on durable storage: RustFS

What the agent produces on its computer outlives the pod. [RustFS](https://rustfs.com/), an open source
S3-compatible object store, runs in the cluster on its own volume, and when the agent is done with a run
everything it placed in `~/.infer/artifacts` or `~/.infer/projects/<project>/artifacts/<session id>` is
uploaded to the `infer-artifacts` bucket under the session id.

```bash
# 1. RustFS in the workspace namespace (S3 API on rustfs:9000, console on rustfs:9001)
task artifacts:install

# 2. A conversation on the desktop: the agent browses and records its screen while it does
task demo TARGET=k8s-desktop PROMPT="browse to example.com"

# 3. The recording in RustFS, under the session id
task artifacts:list

# 4. Or browse the bucket at http://localhost:9001/rustfs/console/ (rustfsadmin / rustfsadmin)
task artifacts:console
```

```text
[2026-10-28 20:25:18 UTC]  59KiB STANDARD <conversation id>/20261028-202514.872.mp4
```

The listing runs in a pod of its own against RustFS, so it still shows the recording after the session's
Orchestrator is suspended or deleted.

From the chat TUI, `/artifacts` (or selecting the `⬇ artifacts` indicator in the status bar) lists the
session's artifacts in its pod through the daemon, resuming a suspended Orchestrator first, and `enter` saves
one under `~/.infer/projects/<project>/artifacts/<session id>/` on your machine (`o` opens it too). That is
the way to grab one file without `kubectl`. RustFS stays the bulk, durable copy.

The upload is a `post_session` [command hook](../../docs/hooks.md) baked into the desktop image
(`desktop/hooks.yaml`). It runs `desktop/upload-artifacts` after every finished run, which reads the session
id from the hook's stdin and mirrors both artifact directories to `infer-artifacts/<session id>/` with the
MinIO client. The workspace's `env` points recordings at
`~/.infer/artifacts`, allow-lists the hook with `INFER_TOOLS_BASH_ALLOW_APPEND`, and carries the endpoint,
bucket and credentials. A pod without `ARTIFACTS_ENDPOINT` skips the upload. The demo credentials sit in
`daemon.yaml` in plain text. Put real ones under the workspace's `forward_env` instead, so they travel
sealed with the session and never land in the Orchestrator spec.

## A real model behind a gateway of its own: the cloud workspace

The `k8s-cloud` workspace runs `ollama_cloud/glm-5.3-flash` and keeps the provider key away from the agent.
It runs on the `k3d-cloud` compute entry, which sets the `standard` mode and lists `OLLAMA_CLOUD_API_KEY` under `gateway_env`. Each teleport
to it deploys an operator `Gateway` beside the workspace. The laptop daemon writes the key into the
gateway's Secret, taking it from its own environment, or else from `.home/.infer/auth.yaml`. The pod only
learns the gateway's URL, so nothing the agent runs can read the key into its context.

```bash
# 1. Hand the laptop daemon the key: export it, or reuse your own auth file
ln -sf ~/.infer/auth.yaml .home/.infer/auth.yaml
task daemon:start

# 2. Teleport a fresh conversation to the cloud workspace and continue it there
task demo TARGET=k8s-cloud PROMPT="say hello from the cluster"

# 3. The gateway holds the key, the agent's pod only knows where the gateway is
kubectl --context k3d-infer-workspaces -n infer-workspaces get gateways
POD=$(kubectl --context k3d-infer-workspaces -n infer-workspaces get pods -l inference-gateway.com/workspace=k8s-cloud -o jsonpath='{.items[0].metadata.name}')
kubectl --context k3d-infer-workspaces -n infer-workspaces exec $POD -- env | grep -E 'INFER_GATEWAY_URL|OLLAMA_CLOUD'
```

The last command prints only `INFER_GATEWAY_URL`. Every session on `k8s-cloud` shares the one Gateway. Each
session's Orchestrator owns it and its Secret, so `infer sessions stop` on the last session, or that
session's retention, deletes both. A teleport whose daemon has no key leaves the stored one in place,
and a changed key rolls the gateway. Once every session on `k8s-cloud` idled out, the Gateway keeps its
Deployment and Secret but runs no pod, and the next turn starts it again.

`mode: all-in-one` runs the gateway inside the pod instead. The key travels sealed with the session, and
the pod's workers start the gateway binary on `127.0.0.1:8080` with it, so the agent can read it.
Credentials the agent itself needs, such as a token to push with, go under `forward_env`.

## Over A2A: the peer protocol

Every workspace entry picks how the laptop daemon talks to the workspace's daemon. The default is the
AG-UI WebSocket binding, and `protocol: a2a` carries the same teleport vocabulary over A2A JSON-RPC on
the same listener instead:

```yaml
  - name: k8s-dev
    compute: k3d
    protocol: a2a
    # the entry's other keys as above
```

The teleport and the relay ride the frames the [Daemon to daemon](../../docs/browser-extension-protocol.md#daemon-to-daemon)
section defines either way, and `infer workspaces list` and the chat TUI show what each workspace
picked. A workspace that serves nothing over its chosen protocol fails the teleport at the provisioning
stage, before it creates anything: the pod image in `daemon.yaml` must be new enough to serve the `/a2a`
peer endpoint on its binding, so run `task image:import` after changing the protocol. See the
[A2A peer endpoint](../../docs/browser-extension-protocol.md#a2a-peer-endpoint).

## Cleanup

```bash
task cleanup
```

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `the Inference Gateway operator is not installed` | Run `task operator:install`, check `kubectl get crd orchestrators.core.inference-gateway.com` |
| `predates runtime: Sandbox` | The operator is too old. Run `task operator:install` |
| `runtime: Sandbox needs agent-sandbox` | The operator started first. `kubectl -n inference-gateway-system rollout restart deployment` |
| `provisioning` fails with `already exists` | An rc of infer left a bare `Sandbox`. `kubectl -n infer-workspaces delete sandboxes --all` |
| `provisioning` hangs, pod `ImagePullBackOff` | Run `task image:import`, the pod runs the `:local` image built from this checkout |
| `k8s-desktop` pod `ErrImageNeverPull` or `ImagePullBackOff` | Run `task desktop:image`, it imports `infer-desktop:local` into the cluster |
| `desktop:screenshot` fails with `array index out of bounds` | No session lives on `k8s-desktop` yet. Run `task demo TARGET=k8s-desktop` first |
| `artifacts:list` says the bucket does not exist | No run finished on `k8s-desktop` since `task artifacts:install`. The first run creates it |
| `provisioning` fails with `did not become ready` | Check `kubectl -n infer-workspaces describe orchestrator` and the pod's logs |
| `session ... is owned by workspace` | The session teleported. Continue with `infer sessions run`, or delete it remotely with `infer sessions stop` |
| `restoring` fails with `does not apply cleanly` | The project changed after the teleport started. Retry |
| `sessions teleport` hangs before `provisioning` | The daemon runs an older infer. Stop it and run `task daemon:start` again, it rebuilds `infer` |
| Teleporting back fails with `did not answer the teleport back` | The pod runs an older infer. Run `task image:import`, then `task desktop:image` |
| Teleporting back fails with `changed since the session left it` | `git stash -u`, teleport back, then `git stash pop` |
| `checkpointing` fails with `not a git checkout with a commit` | A teleport bundles `HEAD`, so the project needs at least one commit |
| The relay drops with `RUN_ERROR` after the laptop slept | The port-forward died. The next `infer sessions run` opens a new one |

Two things to know. The lease a relaying daemon keeps for a remote owner lapses after `lease_ttl` (the
workspace's `idle_ttl` plus five minutes by default): a laptop that cannot reach the pod after that may
reclaim the session locally, with the conversation as of the last checkpoint. And a panel request such as
`list_conversations` from another client in the same project dir may be routed to the relay and answer from
the pod's store.
