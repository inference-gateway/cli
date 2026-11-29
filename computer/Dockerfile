FROM debian:trixie-slim AS venus

ARG TARGETARCH
ENV DEBIAN_FRONTEND=noninteractive

COPY computer/venus-16k.patch /src/venus-16k.patch

# Mesa's Venus driver fails on the 16 KiB memory pages of an Apple silicon host, the one place arm64 computers get a GPU
RUN mkdir /out && \
    if [ "$TARGETARCH" = "arm64" ]; then \
      sed -i 's/^Types: deb$/Types: deb deb-src/' /etc/apt/sources.list.d/debian.sources && \
      apt-get update && \
      apt-get install -y --no-install-recommends \
        ca-certificates dpkg-dev build-essential meson ninja-build pkg-config \
        python3-mako python3-yaml python3-packaging libdrm-dev && \
      cd /src && apt-get source mesa && cd mesa-*/ && \
      patch -p1 < /src/venus-16k.patch && \
      meson setup build -Dbuildtype=release -Dvulkan-drivers=virtio -Dgallium-drivers= -Dplatforms= \
        -Dglx=disabled -Degl=disabled -Dgbm=disabled -Dopengl=false -Dgles1=disabled -Dgles2=disabled \
        -Dllvm=disabled -Dvideo-codecs= -Dtools= && \
      ninja -C build src/virtio/vulkan/libvulkan_virtio.so && \
      cp build/src/virtio/vulkan/libvulkan_virtio.so /out/; \
    fi

FROM debian:trixie-slim AS opentask

ARG OPENTASK_VERSION=v1.19.0
ENV DEBIAN_FRONTEND=noninteractive

# The opentask browser extension, the Chrome build of its release, verified against the release's checksum
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates curl unzip && \
    cd /tmp && \
    curl -fsSLO "https://github.com/inference-gateway/opentask/releases/download/${OPENTASK_VERSION}/browser-extension.zip" && \
    curl -fsSL "https://github.com/inference-gateway/opentask/releases/download/${OPENTASK_VERSION}/browser-extension.zip.sha256" | sha256sum -c - && \
    unzip -q browser-extension.zip -d /opt/opentask

FROM debian:trixie-slim AS fonts

ARG GEIST_VERSION=v1.9.2
ARG GEIST_SHA256=15f066d58dcb99fb10014a49913009fdaf41e464cfb8851a44b44e593c95d3d8
ARG NERD_FONTS_VERSION=v3.5.1
ARG GEIST_MONO_NERD_SHA256=d3ba4a7418cde16963fda0caa4f7ae866c509e0a864ec21e393455e1906e070c
ENV DEBIAN_FRONTEND=noninteractive

# Geist Sans and Geist Mono, the desktop's interface and terminal fonts, verified against a pinned checksum
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates curl unzip xz-utils && \
    curl -fsSL -o /tmp/geist.zip "https://github.com/vercel/geist-font/releases/download/${GEIST_VERSION}/geist-font-${GEIST_VERSION}.zip" && \
    echo "${GEIST_SHA256}  /tmp/geist.zip" | sha256sum -c - && \
    install -d /usr/share/fonts/truetype/geist && \
    unzip -q -j /tmp/geist.zip 'geist-font/Geist/variable/*' 'geist-font/GeistMono/variable/*' 'geist-font/OFL.txt' \
      -d /usr/share/fonts/truetype/geist

# The terminal's Geist Mono patched by Nerd Fonts, so prompts and tools that draw icons find them in one cell each
RUN curl -fsSL -o /tmp/geist-mono-nerd.tar.xz "https://github.com/ryanoasis/nerd-fonts/releases/download/${NERD_FONTS_VERSION}/GeistMono.tar.xz" && \
    echo "${GEIST_MONO_NERD_SHA256}  /tmp/geist-mono-nerd.tar.xz" | sha256sum -c - && \
    install -d /usr/share/fonts/opentype/geist-mono-nerd && \
    tar -xJf /tmp/geist-mono-nerd.tar.xz -C /usr/share/fonts/opentype/geist-mono-nerd LICENSE \
      GeistMonoNerdFontMono-Regular.otf GeistMonoNerdFontMono-Bold.otf \
      GeistMonoNerdFontMono-Italic.otf GeistMonoNerdFontMono-BoldItalic.otf

FROM debian:trixie-slim AS prompt

ARG POWERLEVEL10K_VERSION=v1.21.0
ARG POWERLEVEL10K_SHA256=352e277a60dbdda0a2005758b0c20b35e04a315b98f06bb8a75ef649e9b8c881
ENV DEBIAN_FRONTEND=noninteractive

# Powerlevel10k for zsh, with the gitstatus daemon it would otherwise download at the first prompt in a repository
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates curl && \
    curl -fsSL -o /tmp/powerlevel10k.tar.gz "https://github.com/romkatv/powerlevel10k/archive/refs/tags/${POWERLEVEL10K_VERSION}.tar.gz" && \
    echo "${POWERLEVEL10K_SHA256}  /tmp/powerlevel10k.tar.gz" | sha256sum -c - && \
    install -d /opt/powerlevel10k && \
    tar -xzf /tmp/powerlevel10k.tar.gz -C /opt/powerlevel10k --strip-components=1 && \
    GITSTATUS_CACHE_DIR=/opt/powerlevel10k/gitstatus/usrbin /opt/powerlevel10k/gitstatus/install

FROM debian:trixie-slim

LABEL org.opencontainers.image.title="Inference Gateway Computer"
LABEL org.opencontainers.image.description="The Debian GNOME desktop for computer-use agents: infer daemon on a headless GNOME Shell session, with Chromium and the opentask extension paired to it. Install what an agent needs with cloud-init user-data."
LABEL org.opencontainers.image.vendor="Inference Gateway"
LABEL org.opencontainers.image.authors="Inference Gateway Team"
LABEL org.opencontainers.image.url="https://github.com/inference-gateway/cli"
LABEL org.opencontainers.image.documentation="https://github.com/inference-gateway/cli/blob/main/docs/computer-use.md"
LABEL org.opencontainers.image.source="https://github.com/inference-gateway/cli"
LABEL org.opencontainers.image.licenses="Apache-2.0"

ARG VERSION=""
ARG REVISION=""
ARG BUILD_DATE=""

LABEL org.opencontainers.image.version="${VERSION}"
LABEL org.opencontainers.image.revision="${REVISION}"
LABEL org.opencontainers.image.created="${BUILD_DATE}"

ENV DEBIAN_FRONTEND=noninteractive

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
      ca-certificates curl git tmux zsh ffmpeg \
      dbus dbus-user-session libglib2.0-bin python3-dbusmock \
      gnome-shell \
      nautilus ptyxis gnome-text-editor chromium chromium-sandbox \
      xdg-desktop-portal xdg-desktop-portal-gtk \
      pipewire wireplumber at-spi2-core libgl1-mesa-dri libegl1 libgles2 \
      libvulkan1 mesa-vulkan-drivers vulkan-tools && \
    rm -rf /var/lib/apt/lists/*

RUN --mount=type=bind,from=venus,source=/out,target=/venus \
    cp -a /venus/. "/usr/lib/$(uname -m)-linux-gnu/"

# Ptyxis wraps its shell in systemd-run when the binary exists, and a pod runs no systemd
RUN dpkg-divert --quiet --local --rename --add /usr/bin/systemd-run

# Ptyxis's green icon gives way to a prompt on a black tile, as unkernel.dev draws its terminal
COPY computer/terminal.svg /usr/share/computer/terminal.svg
RUN install -d /usr/local/share/applications && \
    sed 's|^Icon=.*|Icon=/usr/share/computer/terminal.svg|' /usr/share/applications/org.gnome.Ptyxis.desktop \
      > /usr/local/share/applications/org.gnome.Ptyxis.desktop

COPY --from=fonts /usr/share/fonts/truetype/geist /usr/share/fonts/truetype/geist
COPY --from=fonts /usr/share/fonts/opentype/geist-mono-nerd /usr/share/fonts/opentype/geist-mono-nerd
RUN fc-cache -f /usr/share/fonts/truetype/geist /usr/share/fonts/opentype/geist-mono-nerd

COPY --from=prompt /opt/powerlevel10k /opt/powerlevel10k
COPY --from=opentask /opt/opentask /opt/opentask
COPY computer/chromium-flags /etc/chromium.d/opentask
RUN install -d /etc/chromium/policies/managed

COPY computer/shell-extension /usr/share/gnome-shell/extensions/computer@inference-gateway.com
COPY computer/desktop.gschema.override /usr/share/glib-2.0/schemas/90_computer.gschema.override
RUN glib-compile-schemas /usr/share/glib-2.0/schemas

RUN useradd -m -u 1000 -s /bin/zsh infer

# The entrypoint runs as infer, root only to run user-data, so its runtime dir and the two files it writes
# outside its home are seeded for it
RUN install -d -m 0700 -o infer -g infer /run/user/1000 && \
    install -m 0644 -o infer -g infer /dev/null /etc/chromium/policies/managed/opentask.json && \
    install -m 0644 -o infer -g infer /dev/null /etc/chromium.d/sandbox

ARG TARGETARCH
COPY --from=binaries infer-linux-${TARGETARCH} /usr/local/bin/infer
COPY computer/entrypoint.sh /usr/local/bin/computer-entrypoint
COPY computer/wallpaper.sh /usr/local/bin/computer-wallpaper
RUN chmod 0755 /usr/local/bin/infer /usr/local/bin/computer-entrypoint /usr/local/bin/computer-wallpaper

USER infer
WORKDIR /home/infer

ENV XDG_RUNTIME_DIR=/run/user/1000
ENV LANG=C.UTF-8
ENV XDG_SESSION_TYPE=wayland
ENV XDG_CURRENT_DESKTOP=GNOME
ENV WAYLAND_DISPLAY=wayland-0
ENV INFER_IN_CONTAINER=true
ENV INFER_GATEWAY_RUN=false
ENV INFER_GATEWAY_URL=http://inference-gateway:8080

# The token infer init generates must not ship in a public image: the entrypoint mints one per boot.
# The computer is the agent's own, so the apps its Bash tool opens may write its home, as Chromium's profile needs
RUN infer init && \
    sed -i 's/^\(\s*token:\s*\).*/\1""/' /home/infer/.infer/browser_use.yaml && \
    sed -i 's|^    - /tmp$|    - /tmp\n    - /home/infer|' /home/infer/.infer/sandbox.yaml

# zsh with Powerlevel10k's rainbow style, as computer/zshrc adjusts it
COPY --chown=infer:infer computer/zshrc /home/infer/.zshrc
RUN cp /opt/powerlevel10k/config/p10k-rainbow.zsh /home/infer/.p10k.zsh

# GNOME tells a session without GDM once per home that it cannot lock its screen, and a pod's home is new every boot
RUN install -d /home/infer/.local/share/gnome-shell && \
    touch /home/infer/.local/share/gnome-shell/lock-warning-shown

# Ptyxis keeps its profiles at a relocatable path that a schema override cannot reach, so they go to the user's dconf
ARG TERMINAL_PROFILE=org.gnome.Ptyxis.Profile:/org/gnome/Ptyxis/Profiles/computer/
RUN XDG_RUNTIME_DIR=/tmp dbus-run-session -- sh -c "\
      gsettings set ${TERMINAL_PROFILE} label Computer && \
      gsettings set ${TERMINAL_PROFILE} opacity 0.8"

USER root

ENTRYPOINT ["computer-entrypoint"]
