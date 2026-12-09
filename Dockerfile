# Go 1.23 is out of support since August 2025; use a supported release.
FROM golang:1.27 AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /mailcow-exporter ./cmd/main.go

# No operating system in the final image: nothing to patch, no shell for an attacker.
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /mailcow-exporter /mailcow-exporter

# Run unprivileged (nobody).
USER 65534:65534
EXPOSE 9099

ENTRYPOINT [ "/mailcow-exporter" ]
