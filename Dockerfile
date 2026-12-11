# SNMP 监控融合平台 —— 单容器镜像（前端 UI + 后端 API 同端口）
# 构建：docker build -t snmp-mib-ui .
# 运行：docker compose up -d   （或 docker run -p 3001:3001 -v mibui-data:/app/data snmp-mib-ui）

# ---- 前端构建 ----
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# ---- 后端构建 ----
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -o /out/server ./cmd/server

# ---- 运行镜像 ----
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=server /out/server ./server
COPY backend/migrations ./migrations
COPY backend/seed ./seed
COPY deploy/server.docker.yaml ./configs/server.yaml
COPY --from=web /src/frontend/dist ./web
ENV GIN_MODE=release \
    MIBUI_WEB_ROOT=/app/web
EXPOSE 3001
VOLUME ["/app/data"]
ENTRYPOINT ["./server"]
