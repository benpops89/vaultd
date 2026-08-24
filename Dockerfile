FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /vaultd ./cmd/vaultd
RUN mkdir /state

FROM gcr.io/distroless/static-debian12
COPY --from=build /vaultd /usr/local/bin/vaultd
# Pre-create /state owned by UID 1000 so a freshly-mounted named volume is
# writable by the container user (compose runs us as 1000:1000).
COPY --from=build --chown=1000:1000 /state /state
# Run as host UID/GID (set via compose `user:`) so notes written into the
# bind-mounted vault are owned by you, not root.
ENTRYPOINT ["/usr/local/bin/vaultd", "--config", "/etc/vaultd/config.toml"]
