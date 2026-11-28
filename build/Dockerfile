FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
ARG SERVICE
ARG USER

WORKDIR /workspace

COPY go.mod go.sum ./
RUN go mod download

COPY . ./

# Determine main.go path depending on the service
RUN if [ "$SERVICE" = "ca" ]; then \
        MAIN_PATH="./$SERVICE/cmd/server/main.go"; \
    else \
        MAIN_PATH="./$SERVICE/cmd/$SERVICE/main.go"; \
    fi && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -a -ldflags '-extldflags "-static"' \
    -o /app $MAIN_PATH

# Runtime stage targets linux/amd64
FROM alpine:3.21

ARG SERVICE
ARG USER

RUN apk add --no-cache ca-certificates && \
    if [ "$SERVICE" = "csi" ]; then \
        apk add --no-cache e2fsprogs xfsprogs util-linux; \
    fi

WORKDIR /

COPY --from=builder /app /app

USER $USER

ENTRYPOINT ["/app"]
