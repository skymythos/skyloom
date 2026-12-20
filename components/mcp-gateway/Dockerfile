# syntax=docker/dockerfile:1.19
# 从仓库根目录执行 docker build -f components/mcp-gateway/Dockerfile .
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY contracts contracts
COPY libraries libraries
COPY components/mcp-gateway components/mcp-gateway
COPY components/lark-mcp components/lark-mcp
WORKDIR /src/components/mcp-gateway
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fusion-mcp-gateway ./cmd/mcp-gateway
WORKDIR /src/components/lark-mcp
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/larksuite/cli/internal/build.Version=v1.0.98" -o /out/fusion-lark-mcp ./cmd/lark-mcp

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/fusion-mcp-gateway /fusion-mcp-gateway
COPY --from=build /out/fusion-lark-mcp /fusion-lark-mcp
USER 65532:65532
EXPOSE 8093
ENTRYPOINT ["/fusion-mcp-gateway"]
CMD ["serve"]
