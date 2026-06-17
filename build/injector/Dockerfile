# 构建阶段
FROM golang:1.21-alpine AS builder

# 设置工作目录
WORKDIR /app

# 安装必要的构建依赖
RUN apk add --no-cache git make ca-certificates tzdata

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

# 构建注入器（假设入口在cmd/injector，如果不存在可以用类似的路径）
RUN go build -ldflags="-s -w -X main.version=${VERSION:-dev} -X main.commit=${COMMIT:-none} -X main.buildTime=$(date -u +'%Y-%m-%dT%H:%M:%SZ')" \
    -o /app/bin/injector \
    ./cmd/injector || \
    go build -ldflags="-s -w" \
    -o /app/bin/injector \
    ./cmd/controlplane

# 运行阶段
FROM alpine:3.18

# 安装必要的运行时依赖
RUN apk add --no-cache ca-certificates tzdata curl openssl

# 创建非root用户
RUN addgroup -S mesh && adduser -S mesh -G mesh

# 设置工作目录
WORKDIR /app

# 从构建阶段复制二进制文件
COPY --from=builder /app/bin/injector /usr/local/bin/injector

# 复制Sidecar注入模板
COPY deploy/k8s/injector/injector-configmap.yaml /etc/mesh/injector/

# 创建Webhook证书目录
RUN mkdir -p /etc/mesh/webhook-certs /etc/mesh/injector && \
    chown -R mesh:mesh /app /etc/mesh

# 切换到非root用户
USER mesh

# 设置环境变量
ENV MESH_CONTROLPLANE_ADDR=mesh-controlplane.mesh-system.svc:15010 \
    MESH_DATAPLANE_IMAGE=mesh/dataplane:latest \
    MESH_LOG_LEVEL=info

# 暴露端口
# 8443 - Webhook HTTPS端口
# 8080 - HTTP API和健康检查
EXPOSE 8443 8080

# 健康检查
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:8080/healthz || exit 1

# 启动命令
ENTRYPOINT ["/usr/local/bin/injector"]
CMD ["--webhook-port", "8443", "--http-port", "8080"]
