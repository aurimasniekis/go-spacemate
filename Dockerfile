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
 && mkdir /out/data /out/claude-code

# No Claude Code is in the image: the server downloads it from Anthropic into
# /claude-code. It is a glibc program: this is the smallest base it runs on
# (it brings its own TLS; on the static base it does not start).
FROM gcr.io/distroless/base-nossl-debian12:nonroot
COPY --from=build /out/spacemate /usr/local/bin/spacemate
# Empty directories owned by the nonroot user: a new named volume copies this
# ownership, so the server can write its database and Claude Code there.
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build --chown=65532:65532 /out/claude-code /claude-code
COPY LICENSE NOTICE /usr/share/doc/spacemate/
# Claude Code writes below HOME, and /tmp is what a read-only container has.
ENV SPACEMATE_HTTP_LISTEN=0.0.0.0:8090 \
    SPACEMATE_DATA_DIR=/data \
    SPACEMATE_CLAUDE_DIR=/claude-code \
    HOME=/tmp
VOLUME ["/data", "/claude-code"]
EXPOSE 8090
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/spacemate", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/spacemate"]
CMD ["serve"]
