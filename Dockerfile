# syntax=docker/dockerfile:1.7
# The web interface built with Node, embedded into one static Go binary, run
# as an unprivileged user on a distroless base.

# Both build stages run on the builder's own platform and compile for the target,
# which is much faster than emulating it.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/ ./
RUN pnpm install --frozen-lockfile
COPY api/ /src/api/
RUN mkdir -p /src/internal/webui/dist && pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
# The build context has no .git, so the version comes in as arguments.
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" -o /out/spacemate ./cmd/spacemate \
 && mkdir /out/data

# The same with Claude Code, which the assistant needs:
#   docker build --target claude -t spacemate:claude .
FROM node:24-bookworm-slim AS claude
ARG CLAUDE_CODE_VERSION=2.1.358
RUN npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} && npm cache clean --force
# The base has no certificate authorities: Node brings its own, the server
# cannot reach any HTTPS address without these.
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/spacemate /usr/local/bin/spacemate
COPY --from=build --chown=65532:65532 /out/data /data
COPY LICENSE NOTICE /usr/share/doc/spacemate/
# Claude Code works in temporary directories only, so the rest can be read-only.
ENV SPACEMATE_HTTP_LISTEN=0.0.0.0:8090 \
    SPACEMATE_DATA_DIR=/data \
    HOME=/tmp \
    DISABLE_AUTOUPDATER=1
VOLUME /data
EXPOSE 8090
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/spacemate", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/spacemate"]
CMD ["serve"]

# The default: without Claude Code, and with nothing else in it.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/spacemate /usr/local/bin/spacemate
# An empty /data owned by the nonroot user: a new named volume copies this
# ownership, so the server can write its database there.
COPY --from=build --chown=65532:65532 /out/data /data
COPY LICENSE NOTICE /usr/share/doc/spacemate/
ENV SPACEMATE_HTTP_LISTEN=0.0.0.0:8090 \
    SPACEMATE_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/spacemate", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/spacemate"]
CMD ["serve"]
