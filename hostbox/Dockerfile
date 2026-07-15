# The Linux host "VM" for host scenarios (SYSTEM_ARCHITECTURE; addresses the
# "no Linux" gap). A real Debian with real systemd, cron, journald, a sample
# service, and the tools a DevOps engineer debugs a box with. Runs privileged
# (systemd-in-container needs it) — local single-user only, same posture as the
# Docker socket (ADR-002); never network-exposed.
FROM debian:12-slim

ENV container=docker DEBIAN_FRONTEND=noninteractive

RUN apt-get update && apt-get install -y --no-install-recommends \
      systemd systemd-sysv cron rsyslog logrotate \
      bash curl wget vim nano less procps psmisc lsof net-tools iproute2 \
      iputils-ping dnsutils sudo openssh-client git ca-certificates htop file tree \
      python3 jq \
 && rm -rf /var/lib/apt/lists/* \
 # strip units that fight running inside a container
 && rm -f /lib/systemd/system/multi-user.target.wants/* \
          /etc/systemd/system/*.wants/* \
          /lib/systemd/system/local-fs.target.wants/* \
          /lib/systemd/system/sockets.target.wants/*udev* \
          /lib/systemd/system/sockets.target.wants/*initctl* \
 && systemctl set-default multi-user.target \
 && printf 'export PS1="\\u@acme-host:\\w\\$ "\n' >> /root/.bashrc

# A demo application service the scenarios break in various ways.
COPY acme-web.service /etc/systemd/system/acme-web.service
COPY acme-web.py /opt/acme/acme-web.py
RUN mkdir -p /opt/acme /var/lib/acme /var/log/acme \
 && chmod +x /opt/acme/acme-web.py

STOPSIGNAL SIGRTMIN+3
CMD ["/lib/systemd/systemd"]
