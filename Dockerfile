FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /plex-benchmarker ./cmd/plex-benchmarker/

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /plex-benchmarker /usr/local/bin/plex-benchmarker
ENTRYPOINT ["plex-benchmarker"]
