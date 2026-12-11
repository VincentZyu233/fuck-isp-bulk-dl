# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION#v}" \
    -o /out/fuck-isp-bulk-dl ./cmd/fuck-isp-bulk-dl

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/fuck-isp-bulk-dl /app/fuck-isp-bulk-dl
COPY config/config.example.yaml /app/config/config.example.yaml
RUN mkdir -p /app/data && chown -R app:app /app
USER app
EXPOSE 61210
VOLUME ["/app/data"]
ENTRYPOINT ["/app/fuck-isp-bulk-dl"]
