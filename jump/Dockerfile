# The jump/bastion image (SYSTEM_ARCHITECTURE §1/§3, ADR-006): the user's real
# shell. Real kubectl/helm/git/ssh — never emulation. Built by
# `docker compose --profile images build`; instantiated per session by the api.
FROM alpine:3.21
ARG TARGETARCH=amd64
ARG KUBECTL_VERSION=v1.30.4
ARG HELM_VERSION=v3.16.4
ARG TOFU_VERSION=1.8.5

# aws-cli: real AWS CLI (works against the LocalStack sandbox).
# opentofu: the real IaC binary (Apache-2.0; drop-in for terraform). A
# `terraform` symlink is provided so muscle memory + existing docs keep working.
RUN apk add --no-cache bash git openssh-client curl vim nano less jq openssl coreutils tar aws-cli unzip

RUN curl -fsSL -o /usr/local/bin/kubectl \
      "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
 && chmod +x /usr/local/bin/kubectl \
 && curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-${TARGETARCH}.tar.gz" \
      | tar -xz -C /tmp \
 && mv /tmp/linux-${TARGETARCH}/helm /usr/local/bin/helm \
 && rm -rf /tmp/linux-${TARGETARCH} \
 && curl -fsSL -o /tmp/tofu.zip \
      "https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}/tofu_${TOFU_VERSION}_linux_${TARGETARCH}.zip" \
 && unzip -q /tmp/tofu.zip tofu -d /usr/local/bin && rm /tmp/tofu.zip \
 && chmod +x /usr/local/bin/tofu && ln -sf /usr/local/bin/tofu /usr/local/bin/terraform

RUN mkdir -p /work /root/.kube \
 && printf 'export PS1="\\u@acme-jump:\\w$ "\nalias k=kubectl\n' >> /root/.bashrc \
 && git config --global user.name "oncall" \
 && git config --global user.email "oncall@acme.local" \
 && git config --global init.defaultBranch main

WORKDIR /work
CMD ["sleep", "infinity"]
