# api image (SYSTEM_ARCHITECTURE §1). Multi-stage: build static binary, run on alpine.
# NOTE: the api container mounts the host Docker socket at runtime (root-equivalent
# locally, deliberate — ADR-002/003); nothing here must ever expose it to a network.
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api ./cmd/api

FROM alpine:3.21
ARG TARGETARCH=amd64
ARG KUBECTL_VERSION=v1.30.4
ARG KIND_VERSION=v0.24.0
# git: repo seeding into Gitea; docker-cli: required by the kind CLI; kubectl:
# manifest apply + probes. All real tools, driven only by internal/infra.
RUN apk add --no-cache ca-certificates git docker-cli curl \
 && curl -fsSL -o /usr/local/bin/kubectl \
      "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
 && curl -fsSL -o /usr/local/bin/kind \
      "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-linux-${TARGETARCH}" \
 && chmod +x /usr/local/bin/kubectl /usr/local/bin/kind
COPY --from=build /out/api /usr/local/bin/api
# wget ships with busybox; used by the compose healthcheck.
HEALTHCHECK --interval=5s --timeout=3s --retries=12 \
  CMD wget -qO- http://127.0.0.1:8080/api/health >/dev/null || exit 1
ENTRYPOINT ["api"]
