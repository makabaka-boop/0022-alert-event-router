# syntax=docker/dockerfile:1

# ---- build stage ----
FROM golang:1.22-alpine AS build
WORKDIR /src
# modernc.org/sqlite is a pure-Go sqlite implementation, avoiding CGO,
# which keeps the image architecture-independent (linux/arm64 + linux/amd64).
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/alert-router ./cmd/server

# ---- runtime stage ----
FROM scratch
COPY --from=build /out/alert-router /alert-router
VOLUME ["/data"]
ENV DB_PATH=/data/alert.db
EXPOSE 8080
ENTRYPOINT ["/alert-router"]
