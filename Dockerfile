FROM golang:alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=0.1.0
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/databay ./cmd/databay

FROM alpine:3.21

RUN adduser -D -u 10001 databay && mkdir -p /data && chown databay:databay /data
COPY --from=builder /out/databay /usr/local/bin/databay

USER databay
VOLUME ["/data"]
EXPOSE 8770

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8770/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/databay"]
CMD ["serve", "--listen", "0.0.0.0:8770", "--data-dir", "/data"]
