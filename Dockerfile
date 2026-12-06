# Sentinel — Milestone 1 image. Multi-stage: build the Go binary, ship it
# in a minimal image with the static web UI.
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /sentinel ./cmd/sentinel

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=build /sentinel /usr/local/bin/sentinel
COPY web ./web
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["sentinel"]
