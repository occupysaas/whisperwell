# The first two stages run on the computer that builds and cross-compile, so an
# image for another architecture needs no emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api/slack/ api/slack/
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/
COPY web/src/locales/ web/src/locales/
COPY --from=web /src/web/dist/ web/dist/
COPY LICENSE NOTICE ./
COPY scripts/notices.sh scripts/
RUN ./scripts/notices.sh /licenses
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-X main.version=$VERSION" -o /whisperwell ./cmd/whisperwell

# Only certificates, time zones and a user without rights: no shell.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.source=https://github.com/occupysaas/whisperwell \
      org.opencontainers.image.licenses=Apache-2.0
COPY --from=server /licenses /licenses
COPY --from=server /whisperwell /whisperwell
# Inside the container. Whoever starts it decides what is published.
ENV WHISPERWELL_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/whisperwell"]
