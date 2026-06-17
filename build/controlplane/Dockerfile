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

# 构建控制平面
RUN go build -ldflags="-s -w -X main.version=${VERSION:-dev} -X main.commit=${COMMIT:-none} -X main.buildTime=$(date -u +'%Y-%m-%dT%H:%M:%SZ')" \
    -o /app/bin/controlplane \
    ./cmd/controlplane

# 运行阶段
FROM alpine:3.18

# 安装必要的运行时依赖
RUN apk add --no-cache ca-certificates tzdata curl iputils

# 创建非root用户
RUN addgroup -S mesh && adduser -S mesh -G mesh

# 设置工作目录
WORKDIR /app

# 从构建阶段复制二进制文件
COPY --from=builder /app/bin/controlplane /usr/local/bin/controlplane

# 复制配置文件
COPY configs/controlplane.yaml /etc/mesh/config/controlplane.yaml

# 设置权限
RUN chown -R mesh:mesh /app /etc/mesh

# 切换到非root用户
USER mesh

# 设置环境变量
ENV MESH_CONFIG_PATH=/etc/mesh/config/controlplane.yaml \
    MESH_LOG_LEVEL=info

# 暴露端口
EXPOSE 15010 15011 8080 9090

# 健康检查
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:8080/healthz || exit 1

# 启动命令
ENTRYPOINT ["/usr/local/bin/controlplane"]
CMD ["--config", "/etc/mesh/config/controlplane.yaml"]
