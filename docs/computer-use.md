# Computer Use

[← Back to README](../README.md)

**What** - tools that let the agent inspect and control a desktop: read accessible controls,
press them by label, capture screenshots, and drive the mouse and keyboard.
**Why** - some tasks only exist in a GUI, and structured accessibility data is cheaper and
more precise than guessing coordinates from a screenshot.
**How** - enable `computer_use.yaml`, then the agent uses the `Computer` and `GetLatestFrame`
tools. Prefer the `accessibility` action and fall back to `screenshot`.

Computer Use is **off by default**. Turn it on in `computer_use.yaml` (or with `INFER_COMPUTER_USE_ENABLED=true`):

```yaml
# .infer/computer_use.yaml
enabled: true
rate_limit:
  enabled: true
screenshot:
  streaming_enabled: true   # starts the screen frame source GetLatestFrame reads from
```

The display backend is detected automatically on macOS, Linux and Windows. The accessibility tree is
read on macOS and on Linux under X11 or GNOME Wayland (AT-SPI2, which needs `at-spi2-core` and a session
D-Bus). Other Wayland compositors and Windows fall back to screenshots. On macOS the screen is streamed only
when the process holds the Screen Recording permission. Without it the frame source stays off and the log says
so once, instead of asking macOS for the screen every few seconds. On GNOME Wayland
(`XDG_CURRENT_DESKTOP` names GNOME) the pointer and keyboard go through mutter's remote desktop session, and
screenshots and window positions come from the shell, which answers only in unsafe mode - the
[computer image](#the-computer-image) is the place for that, not your own desktop. Actions are governed by
`computer_use.enabled`, rate limits and `computer_use.approval`. The
[desktop app](https://github.com/inference-gateway/desktop) visualizes what the agent is doing
(monitor, screen overlay, approvals). For a sandboxed desktop to drive, see
[examples/computer-use](../examples/computer-use/). To give an agent a desktop of its own in a Kubernetes
pod, see the [desktop workspace](../examples/session-teleport/README.md#a-computer-of-its-own-the-desktop-workspace).

## The computer image

`ghcr.io/inference-gateway/computer`, released with the CLI under the same version tags, is a Debian 13 desktop for
an agent of its own: `infer daemon` on a headless GNOME Shell session (Wayland, 1280x800) with the stock GNOME look
in its dark scheme, set in Geist Sans and Geist Mono, Files, Text Editor and Ptyxis, a terminal at 80% opacity
running zsh with Powerlevel10k in Geist Mono's Nerd Font that follows the colour scheme, plus `tmux` so an agent
can run interactive programs such as `infer chat` from its Bash tool. `ffmpeg` and `ffprobe` are on the image too,
so an agent can inspect, cut and encode audio and video without installing anything. Vulkan is there as well, with
`vulkaninfo` to check it: an app finds the host's GPU when the pod is given one, through Mesa's Venus driver, and
renders on the CPU when it is not. On arm64 that driver is built with a change for the 16 KiB memory pages of an
Apple silicon host, where the driver Debian ships fails. GTK apps expose their accessibility tree there, so the
agent reads and presses controls by label before it falls back to screenshots. A small shell extension puts the
shell in unsafe mode, which is what lets the daemon take screenshots and place windows, and shows the computer's
resources in the top bar, as unkernel.dev's page does: CPU, memory, disk, network and GPU meters, amber from 85%
and red from 95%. Behind them each resource has its facts and a sparkline of the last three minutes, sampled every
5 seconds, so a spike shows where it happened. CPU, memory and disk I/O are the container's own, read from its
cgroup, not the node's. The GPU line counts the frames the desktop draws and the Vulkan line names the device in
use. At the far right a Control Center takes the place of GNOME's quick settings: the computer's uptime, a
screenshot, a new wallpaper, the resources, the desktop's log, About this computer, and Restart, which stops the
daemon so the container restarts. While the agent drives, the computer shows it as the desktop app's overlay does:
a breathing indigo border along the screen's edges, a dot gliding from the pointer to each target, a ripple on a
click and the keys it types above the dock. Taking the screen over clears them, and the border fades once the agent
rests. A stand-in `org.freedesktop.login1` answers the shell, as a pod runs no systemd. Every boot fetches a random
photo from Lorem Picsum (Unsplash photos, under the Unsplash License) as the wallpaper, credits its author in the
bottom corner, and keeps Debian's default when the computer is offline. The container starts as root for that and
drops to the `infer` user before the desktop starts. To look at the image without the desktop app, `task
test:computer:os` boots it with VNC (see `tests/computer/os`).

The browser is Chromium, first in the overview dash, with the [opentask](https://github.com/inference-gateway/opentask)
extension preloaded. At every boot the entrypoint mints a bridge token, writes it into Chromium's managed
policy for the extension and hands it to the daemon as `INFER_BROWSER_USE_EXTENSION_TOKEN`, with the browser
tools on and their backend set to `extension`. The pairing listens on port 52790, since a pod's daemon has its own
binding on 52789. So the browser tools work out of the box through the same
Chromium the agent sees on its screen. Chromium stays closed until a browser command needs it: the entrypoint
sets `INFER_BROWSER_USE_EXTENSION_OPEN=chromium`, so the first `BrowserNavigate` opens it, the extension
connects without a click, and the command runs. A workspace that wants its own pairing sets
`INFER_BROWSER_USE_EXTENSION_TOKEN` or `INFER_BROWSER_USE_EXTENSION_PORT` in its `env`, and the policy follows.
Chromium keeps its sandbox where the pod allows unprivileged namespaces, as a pod in a user namespace does. Where
they are denied, as under a plain `docker run`, the entrypoint says so on the console and starts Chromium without it.

A workspace installs what else its agents need with [`user_data`](daemon.md#workspaces-and-teleports), a
cloud-init user-data script the pod runs as root when it boots. Its output lands in
`/var/log/cloud-init-output.log`. Nothing opens at boot - an app with a desktop entry shows in the app grid:

```yaml
# ~/.infer/daemon.yaml
workspaces:
  - name: ubuntu-desktop
    kind: kubernetes
    namespace: agents
    image: ghcr.io/inference-gateway/computer:latest
    env:
      INFER_COMPUTER_USE_ENABLED: "true"
    user_data: |
      #!/bin/sh
      set -e
      apt-get update
      apt-get install -y --no-install-recommends gimp
```

Without `user_data` the pod boots straight to the desktop. `task container:build:computer` builds
the image locally as `ghcr.io/inference-gateway/computer:local`.

## Window apps and the run

An agent opens a window app on its computer with a detached `Bash` call, which makes it a background shell.
A run normally waits for its background shells before it finishes, up to
`a2a.task.agent_mode_max_wait_seconds`. A shell whose process shows a window on the computer's display is the
exception: it stays open for the person and for later turns, so the run finishes without it. When the app
exits later, its completion note starts a new turn like any background note.

This needs `computer_use.enabled` and a GNOME Wayland session, which the computer image provides. Every other
background shell - a build, a server, a long script - holds the run exactly as before.

## The person's take-over

A person can drive the same screen from the web terminal's Screen view without
going through the tool layer: the **Take over** button claims it, pointer,
wheel and keyboard on the image act on it directly, and **Done** (or `Esc`
twice) hands it back. A client can also hold a pointer button down, move and
let go, which drags, and a button still down at the hand-back is released. While the person holds the screen the agent is held - its
input actions wait until the hand-back and its observations keep working - and
the run state tells every client who drives (`screenControl.held` on the run
stream). The take-over resolves an open approval box for a `Computer` call as
rejected and queues one continue message on hand-back, so the next turn starts
from a fresh screenshot. The person's inputs enter no transcript. See the
web terminal's [live screen](web-terminal.md#live-screen).

The streamed screen follows the person while they hold it. Outside a hold the worker captures a frame every
`computer_use.screenshot.capture_interval` seconds (3 by default). During a hold it captures twice a second
and once more right after each input, and a frame read that follows an input waits up to a second for that
capture, so the view shows what the input did. The configured interval applies again after the hand-back.

## Related

- [Tools Reference](tools-reference.md#accessibility-provider) - the computer-use tools and the accessibility provider
- [Configuration Reference](configuration-reference.md#computer-use-computer_useyaml) - approval and rate limits, then screen recording
- [Vision](vision.md) - how frames are annotated for text-only models
