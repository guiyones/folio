# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS builder

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /src

# Cache dependencies first
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" \
    -o /out/folio ./cmd/folio

FROM scratch

# Root CA certificates (TLS to SEFAZ) and timezone data
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo

COPY --from=builder /out/folio /folio

# Run as non-root numeric UID/GID
USER 65532:65532
EXPOSE 8080

ENTRYPOINT ["/folio"]
CMD ["serve"]
