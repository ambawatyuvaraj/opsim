# 202-permissions — acme-web crashes: permission denied on its data directory (junior)

A classic: the service runs as an unprivileged user but its data dir is root-owned. Fix ownership, not the service user.
