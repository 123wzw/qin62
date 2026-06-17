# 构建阶段
FROM golang:1.21-alpine AS builder

# 设置工作目录
WORKDIR /app

# 安装必要的构建依赖
RUN apk add --no-cache git make ca-certificates tzdata iptables ip6tables

# 设置Go环境变量
ENV GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64

# 复制go.mod和go.sum
COPY go.mod go.sum ./

# 下载依赖（缓存层）
RUN go mod download

# 复制源代码
COPY . .

# 构建数据平面
RUN go build -ldflags="-s -w -X main.version=${VERSION:-dev} -X main.commit=${COMMIT:-none} -X main.buildTime=$(date -u +'%Y-%m-%dT%H:%M:%SZ')" \
    -o /app/bin/dataplane \
    ./cmd/dataplane

# 运行阶段
FROM alpine:3.18

# 安装必要的运行时依赖
# iptables用于流量重定向，ca-certificates用于TLS
RUN apk add --no-cache \
    ca-certificates \
    tzdata \
    curl \
    iptables \
    ip6tables \
    iproute2 \
    net-tools

# 创建mesh用户和组（UID 1337用于iptables排除）
RUN addgroup -S mesh -g 1337 && \
    adduser -S mesh -u 1337 -G mesh

# 设置工作目录
WORKDIR /app

# 从构建阶段复制二进制文件
COPY --from=builder /app/bin/dataplane /usr/local/bin/dataplane

# 复制配置文件
COPY configs/dataplane.yaml /etc/mesh/config/dataplane.yaml

# 创建配置和证书目录
RUN mkdir -p /etc/mesh/certs /var/log/mesh && \
    chown -R mesh:mesh /app /etc/mesh /var/log/mesh

# 设置capabilities，允许非root用户操作iptables
RUN setcap cap_net_admin,cap_net_raw+eip /usr/local/bin/dataplane

# 切换到mesh用户
USER mesh

# 设置环境变量
ENV MESH_CONFIG_PATH=/etc/mesh/config/dataplane.yaml \
    MESH_LOG_LEVEL=info

# 暴露端口
# 15000 - 管理端口
# 15001 - 出站流量代理
# 15006 - 入站流量代理
# 15020 - 健康检查和指标
EXPOSE 15000 15001 15006 15020

# 健康检查
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:15020/healthz || exit 1

# 启动命令
ENTRYPOINT ["/usr/local/bin/dataplane"]
CMD ["--config", "/etc/mesh/config/dataplane.yaml"]
