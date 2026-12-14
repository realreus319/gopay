# syntax=docker/dockerfile:1

# ---------- 1) 构建前端 ----------
FROM node:20-alpine AS web
WORKDIR /web
RUN npm config set registry https://registry.npmmirror.com
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---------- 2) 构建后端（含 SQLite，需要 CGO）----------
# 用 Debian(glibc) 构建：go-sqlite3 的 cgo 绑定在 musl 上会因 off64_t/pread64 报错。
FROM golang:1.24-bookworm AS backend
RUN sed -i 's#deb.debian.org#mirrors.aliyun.com#g; s#security.debian.org#mirrors.aliyun.com#g' /etc/apt/sources.list.d/debian.sources 2>/dev/null || true
RUN apt-get update && apt-get install -y --no-install-recommends build-essential ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go env -w GOPROXY=https://goproxy.cn,direct && go mod download
COPY server/ ./
# 把前端产物放进 embed 目录
COPY --from=web /web/dist ./src/static/dist
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gopay ./src

# ---------- 3) 运行时 ----------
FROM debian:bookworm-slim
RUN sed -i 's#deb.debian.org#mirrors.aliyun.com#g; s#security.debian.org#mirrors.aliyun.com#g' /etc/apt/sources.list.d/debian.sources 2>/dev/null || true
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata wget && rm -rf /var/lib/apt/lists/* && \
    groupadd -r gopay && useradd -r -g gopay -d /data gopay
ENV TZ=Asia/Shanghai
WORKDIR /data
COPY --from=backend /out/gopay /usr/local/bin/gopay
# 数据目录（SQLite 库、备份、上传）由卷挂载持久化
VOLUME ["/data"]
EXPOSE 8080
USER gopay
ENTRYPOINT ["/usr/local/bin/gopay"]
CMD ["-host", "0.0.0.0", "-port", "8080", "-db", "/data/pay.db", "-migrate"]
