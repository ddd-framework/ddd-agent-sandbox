# syntax=docker/dockerfile:1.10
# sandbox-broker: api, edge and transfer roles of the sandbox service (README.md). One static binary on scratch,
# standard library only; runs as 65534 with a read-only root file system (no writes at all, no Kubernetes API).
#
#   docker build -t ddd-agent-sandbox-broker broker
#   docker build -t ddd-agent-sandbox-broker --build-arg VERSION=0.7.0 broker
#
# The CA bundle is copied for https drive upstreams of the transfer role.
ARG VERSION=0.0.0-dev

FROM golang:1.27.4-trixie@sha256:f18c3d73a184fb0582828510722e723b63a93f7188d11dd223d9be6f6880e65d AS build
ARG VERSION
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go vet ./... \
    && CGO_ENABLED=0 GOFLAGS=-buildvcs=false go test ./... \
    && CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/broker .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/broker /broker
USER 65534:65534
EXPOSE 8080 8090 9090
ENTRYPOINT ["/broker"]
