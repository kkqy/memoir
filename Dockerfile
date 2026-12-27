FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY server/ server/
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /memoir ./server

FROM ghcr.io/typst/typst:0.15.1 AS typesetter

FROM debian:trixie-slim
WORKDIR /app
COPY --from=typesetter /bin/typst /usr/local/bin/typst
# 中文印刷字体与排版程序随镜像提供，导出时不下载外部资源。
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates fonts-noto-cjk \
    && rm -rf /var/lib/apt/lists/* \
    && typst fonts | grep -Fx "Noto Serif CJK SC" \
    && install -d -o 10001 -g 10001 -m 700 /app/.tmp
COPY --from=build /memoir /app/memoir
ENV TMPDIR=/app/.tmp
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/app/memoir"]
