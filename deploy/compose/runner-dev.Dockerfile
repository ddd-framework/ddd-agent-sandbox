# syntax=docker/dockerfile:1.10
# Dev image of the runner for the compose test: the toolkit layers of runner/Dockerfile (target `python`, built by
# deploy/compose/up.sh as sbx-it/runner-toolkit:local) plus the runner binary compiled from the working tree. Unlike the
# release build it skips the unit tests, so the compose test runs while a lane's tests are still red. Never deployed.
# (The runner's Go tests in a container need `docker run --init`: they reap orphaned processes like tini does.)
#
#   docker build --target python -t sbx-it/runner-toolkit:local runner
#   docker build -f deploy/compose/runner-dev.Dockerfile -t sbx-it/runner:local runner
ARG TOOLKIT_IMAGE=sbx-it/runner-toolkit:local
ARG CONTRACT_VERSION=0.7.0-dev

FROM golang:1.27.4-trixie@sha256:f18c3d73a184fb0582828510722e723b63a93f7188d11dd223d9be6f6880e65d AS runner-build
ARG CONTRACT_VERSION
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w -X main.contractVersion=${CONTRACT_VERSION}" -o /out/sandbox-runner .

FROM ${TOOLKIT_IMAGE}
ARG CONTRACT_VERSION
COPY --from=runner-build /out/sandbox-runner /usr/local/bin/sandbox-runner
RUN ln -sf /usr/local/bin/sandbox-runner /usr/local/bin/drive \
    && find / -xdev -perm /6000 -type f -exec chmod a-s {} + 2>/dev/null; \
    mkdir -p /workspace /var/lib/sandbox-drive && chmod 0777 /workspace \
    && echo base > /etc/sandbox-toolkit \
    && echo "$CONTRACT_VERSION" > /etc/sandbox-contract-version
ENV PORT=8080 \
    LANG=C.UTF-8
USER 0:0
WORKDIR /
EXPOSE 8080 8081
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/sandbox-runner"]
