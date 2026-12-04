# Test kit of the compose test: the fake drive and sbxtool (key generation, token minting, in-network probes) as static
# binaries on scratch. Test infrastructure only, never deployed.
FROM golang:1.27.4-trixie@sha256:f18c3d73a184fb0582828510722e723b63a93f7188d11dd223d9be6f6880e65d AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go vet ./... \
    && CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w" -o /out/fakedrive ./cmd/fakedrive \
    && CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w" -o /out/sbxtool ./cmd/sbxtool

FROM scratch
COPY --from=build /out/fakedrive /out/sbxtool /
USER 65534:65534
ENTRYPOINT ["/fakedrive"]
