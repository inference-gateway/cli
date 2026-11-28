ARG COMPUTER_IMAGE=ghcr.io/inference-gateway/computer:local

# Debian builds gnome-remote-desktop with RDP only, so this stage rebuilds the same source with VNC on.
# Headless mode would hand each VNC client a new empty monitor, so it mirrors the desktop's monitor instead.
FROM debian:trixie-slim AS vnc
RUN sed -i 's/^Types: deb$/Types: deb deb-src/' /etc/apt/sources.list.d/debian.sources && \
    apt-get update && \
    apt-get build-dep -y gnome-remote-desktop && \
    apt-get install -y --no-install-recommends dpkg-dev libvncserver-dev
WORKDIR /src
RUN apt-get source gnome-remote-desktop && \
    cd gnome-remote-desktop-*/ && \
    sed -i 's/"vnc-screen-share-mode", GRD_RDP_SCREEN_SHARE_MODE_EXTEND/"vnc-screen-share-mode", GRD_VNC_SCREEN_SHARE_MODE_MIRROR_PRIMARY/' src/grd-settings-user.c && \
    grep -q '"vnc-screen-share-mode", GRD_VNC_SCREEN_SHARE_MODE_MIRROR_PRIMARY' src/grd-settings-user.c && \
    meson setup build --prefix=/usr -Dvnc=true -Dfdk_aac=false -Dtests=false -Dman=false && \
    meson compile -C build && \
    install -D build/src/gnome-remote-desktop-daemon /out/gnome-remote-desktop-daemon && \
    install -D build/src/grdctl /out/grdctl

FROM ${COMPUTER_IMAGE}
RUN apt-get update && \
    apt-get install -y --no-install-recommends gnome-remote-desktop libvncserver1 novnc && \
    rm -rf /var/lib/apt/lists/*
COPY --from=vnc /out/ /tmp/grd/
RUN install -m 0755 /tmp/grd/gnome-remote-desktop-daemon "$(dpkg -L gnome-remote-desktop | grep '/gnome-remote-desktop-daemon$')" && \
    install -m 0755 /tmp/grd/grdctl /usr/bin/grdctl && \
    rm -rf /tmp/grd
COPY tests/computer/os/vnc.sh /usr/local/bin/computer-vnc
RUN chmod 0755 /usr/local/bin/computer-vnc

EXPOSE 5900 6080
ENTRYPOINT ["computer-vnc"]
CMD ["daemon"]
