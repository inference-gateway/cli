# The computer OS

Boots the computer image in Docker with a VNC server, to look at and drive the desktop without the desktop app.

```sh
task container:build:computer
task test:computer:os
open http://localhost:6080/vnc.html
```

The password is `computer`. A VNC client works too: `open vnc://localhost:5900`.

The shell extension is mounted from `computer/shell-extension`, so after editing it, `task test:computer:os` restarts the
desktop with the change. `docker compose -f tests/computer/os/compose.yaml down` stops it.
