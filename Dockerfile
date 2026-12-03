# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} \
    go build -trimpath -ldflags="-s -w" -o /out/vnstat-reporter ./cmd/vnstat-reporter

# Extract vnstat & vnstatd only (omitting vnstati and its ~22MB libgd/X11/AVIF dependencies)
FROM alpine:3.21 AS vnstat-extractor

RUN apk add --no-cache vnstat

FROM alpine:3.21

RUN apk add --no-cache sqlite-libs tzdata ca-certificates \
    && mkdir -p /var/lib/vnstat

WORKDIR /app

COPY --from=vnstat-extractor /usr/bin/vnstat /usr/bin/vnstat
COPY --from=vnstat-extractor /usr/sbin/vnstatd /usr/sbin/vnstatd
COPY --from=vnstat-extractor /etc/vnstat.conf /etc/vnstat.conf
COPY --from=builder /out/vnstat-reporter /usr/local/bin/vnstat-reporter
COPY docker/entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["--daemon"]
