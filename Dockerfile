# syntax=docker/dockerfile:1

FROM golang:1.27-bookworm AS go-builder
WORKDIR /src
ARG VERSION=0.1.25
ARG COMMIT=""
ARG BUILD_TIME=""
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN LDFLAGS="-s -w -X github.com/elda27/vibe-planet/internal/version.Version=${VERSION} -X github.com/elda27/vibe-planet/internal/version.Commit=${COMMIT} -X github.com/elda27/vibe-planet/internal/version.BuildTime=${BUILD_TIME}" \
 && mkdir -p /out/agent-binaries \
 && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/vibe-planet-server ./cmd/vibe-planet-server \
 && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/vibe-planet-cli ./cmd/vibe-planet-cli \
 && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-linux-amd64 ./cmd/vibe-planet-agent \
 && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-linux-arm64 ./cmd/vibe-planet-agent \
 && CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-darwin-amd64 ./cmd/vibe-planet-agent \
 && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-darwin-arm64 ./cmd/vibe-planet-agent \
 && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-windows-amd64.exe ./cmd/vibe-planet-agent \
 && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags "${LDFLAGS}" -o /out/agent-binaries/vibe-planet-agent-windows-arm64.exe ./cmd/vibe-planet-agent \
 && cp /out/agent-binaries/vibe-planet-agent-linux-amd64 /out/vibe-planet-agent

FROM node:22-bookworm-slim AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git bash \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=go-builder /out/vibe-planet-server /app/vibe-planet-server
COPY --from=go-builder /out/vibe-planet-agent /app/vibe-planet-agent
COPY --from=go-builder /out/vibe-planet-cli /app/vibe-planet-cli
COPY --from=go-builder /out/agent-binaries /app/agent-binaries
COPY --from=web-builder /src/web/dist /app/dist
ENV PATH="/app:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
    HOME="/tmp" \
    VP_AGENT_BIN_DIR="/app/agent-binaries"
USER 65532:65532
EXPOSE 8080 8443
ENTRYPOINT ["/app/vibe-planet-server"]
CMD ["-config", "/config/vibe-planet.json"]
