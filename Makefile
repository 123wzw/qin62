# Makefile for Service Mesh Project
# 项目构建、测试、部署脚本

# ==================== 变量定义 ====================

# 项目信息
PROJECT_NAME := mesh
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_TIME := $(shell date -u +'%Y-%m-%dT%H:%M:%SZ')

# Go 配置
GO := go
GOFMT := gofmt
GOLINT := golint
GO_VET := go vet
GO_TEST := go test
GO_BUILD := go build
GO_FLAGS := -v
GO_LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.buildTime=$(BUILD_TIME)

# 目录配置
BIN_DIR := bin
CMD_DIR := cmd
PKG_DIR := pkg
CONFIG_DIR := configs
DEPLOY_DIR := deploy
BUILD_DIR := build

# 二进制文件名称
CONTROLPLANE_BIN := $(BIN_DIR)/controlplane
DATAPLANE_BIN := $(BIN_DIR)/dataplane
INJECTOR_BIN := $(BIN_DIR)/injector
MESHCTL_BIN := $(BIN_DIR)/meshctl

# Docker 配置
DOCKER := docker
DOCKER_BUILD := docker build
IMAGE_REGISTRY ?= mesh
IMAGE_TAG ?= $(VERSION)

CONTROLPLANE_IMAGE := $(IMAGE_REGISTRY)/controlplane:$(IMAGE_TAG)
DATAPLANE_IMAGE := $(IMAGE_REGISTRY)/dataplane:$(IMAGE_TAG)
INJECTOR_IMAGE := $(IMAGE_REGISTRY)/injector:$(IMAGE_TAG)

# Kubernetes 配置
KUBECTL := kubectl
K8S_NAMESPACE := mesh-system
K8S_DIR := $(DEPLOY_DIR)/k8s
K8S_INJECTOR_DIR := $(K8S_DIR)/injector
K8S_EXAMPLES_DIR := $(K8S_DIR)/examples

# 测试配置
TEST_FLAGS := -v -race -cover
TEST_OUTPUT := coverage.out

# ==================== 默认目标 ====================

.PHONY: all
all: help

# ==================== 帮助信息 ====================

.PHONY: help
help:
	@echo "Service Mesh Project Makefile"
	@echo ""
	@echo "用法:"
	@echo "  make [目标]"
	@echo ""
	@echo "构建目标:"
	@echo "  build                 构建所有二进制文件"
	@echo "  build-controlplane    构建控制平面"
	@echo "  build-dataplane       构建数据平面"
	@echo "  build-injector        构建注入器"
	@echo "  build-meshctl         构建meshctl命令行工具"
	@echo ""
	@echo "代码质量目标:"
	@echo "  fmt                   格式化代码"
	@echo "  vet                   静态代码检查"
	@echo "  lint                  代码风格检查"
	@echo "  test                  运行单元测试"
	@echo "  test-coverage         运行测试并生成覆盖率报告"
	@echo ""
	@echo "Docker 目标:"
	@echo "  docker-build          构建所有Docker镜像"
	@echo "  docker-push           推送所有Docker镜像"
	@echo "  docker-push-latest    推送并标记为latest"
	@echo ""
	@echo "Kubernetes 目标:"
	@echo "  deploy                部署服务网格到K8s"
	@echo "  undeploy              从K8s卸载服务网格"
	@echo "  deploy-examples       部署示例服务"
	@echo "  undeploy-examples     卸载示例服务"
	@echo ""
	@echo "清理目标:"
	@echo "  clean                 清理构建产物"
	@echo "  clean-docker          清理Docker镜像"
	@echo ""
	@echo "其他目标:"
	@echo "  version               显示版本信息"
	@echo "  generate              生成代码（如protobuf）"
	@echo "  verify                运行所有验证检查"

# ==================== 构建目标 ====================

.PHONY: build
build: build-controlplane build-dataplane build-injector build-meshctl

$(BIN_DIR):
	mkdir -p $(BIN_DIR)

.PHONY: build-controlplane
build-controlplane: $(BIN_DIR)
	@echo "构建控制平面..."
	$(GO_BUILD) $(GO_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(CONTROLPLANE_BIN) ./$(CMD_DIR)/controlplane
	@echo "✓ 控制平面构建完成: $(CONTROLPLANE_BIN)"

.PHONY: build-dataplane
build-dataplane: $(BIN_DIR)
	@echo "构建数据平面..."
	$(GO_BUILD) $(GO_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(DATAPLANE_BIN) ./$(CMD_DIR)/dataplane
	@echo "✓ 数据平面构建完成: $(DATAPLANE_BIN)"

.PHONY: build-injector
build-injector: $(BIN_DIR)
	@echo "构建注入器..."
	if [ -d "$(CMD_DIR)/injector" ]; then \
		$(GO_BUILD) $(GO_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(INJECTOR_BIN) ./$(CMD_DIR)/injector; \
	else \
		$(GO_BUILD) $(GO_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(INJECTOR_BIN) ./$(CMD_DIR)/controlplane; \
	fi
	@echo "✓ 注入器构建完成: $(INJECTOR_BIN)"

.PHONY: build-meshctl
build-meshctl: $(BIN_DIR)
	@echo "构建meshctl..."
	$(GO_BUILD) $(GO_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(MESHCTL_BIN) ./$(CMD_DIR)/meshctl
	@echo "✓ meshctl构建完成: $(MESHCTL_BIN)"

# ==================== 代码质量目标 ====================

.PHONY: fmt
fmt:
	@echo "格式化代码..."
	$(GOFMT) -w $(CMD_DIR) $(PKG_DIR)
	@echo "✓ 代码格式化完成"

.PHONY: vet
vet:
	@echo "静态代码检查..."
	$(GO_VET) ./...
	@echo "✓ 静态代码检查通过"

.PHONY: lint
lint:
	@echo "代码风格检查..."
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	elif command -v $(GOLINT) >/dev/null 2>&1; then \
		$(GOLINT) ./...; \
	else \
		echo "警告: 未安装lint工具，跳过lint检查"; \
	fi
	@echo "✓ 代码风格检查完成"

.PHONY: test
test:
	@echo "运行单元测试..."
	$(GO_TEST) $(TEST_FLAGS) ./...
	@echo "✓ 单元测试完成"

.PHONY: test-coverage
test-coverage:
	@echo "运行测试并生成覆盖率报告..."
	$(GO_TEST) $(TEST_FLAGS) -coverprofile=$(TEST_OUTPUT) ./...
	$(GO) tool cover -html=$(TEST_OUTPUT) -o coverage.html
	@echo "✓ 覆盖率报告生成完成: coverage.html"

# ==================== Docker 目标 ====================

.PHONY: docker-build
docker-build: docker-build-controlplane docker-build-dataplane docker-build-injector

.PHONY: docker-build-controlplane
docker-build-controlplane:
	@echo "构建控制平面Docker镜像..."
	$(DOCKER_BUILD) \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		-f $(BUILD_DIR)/controlplane/Dockerfile \
		-t $(CONTROLPLANE_IMAGE) .
	@echo "✓ 控制平面镜像构建完成: $(CONTROLPLANE_IMAGE)"

.PHONY: docker-build-dataplane
docker-build-dataplane:
	@echo "构建数据平面Docker镜像..."
	$(DOCKER_BUILD) \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		-f $(BUILD_DIR)/dataplane/Dockerfile \
		-t $(DATAPLANE_IMAGE) .
	@echo "✓ 数据平面镜像构建完成: $(DATAPLANE_IMAGE)"

.PHONY: docker-build-injector
docker-build-injector:
	@echo "构建注入器Docker镜像..."
	$(DOCKER_BUILD) \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		-f $(BUILD_DIR)/injector/Dockerfile \
		-t $(INJECTOR_IMAGE) .
	@echo "✓ 注入器镜像构建完成: $(INJECTOR_IMAGE)"

.PHONY: docker-push
docker-push: docker-push-controlplane docker-push-dataplane docker-push-injector

.PHONY: docker-push-controlplane
docker-push-controlplane:
	@echo "推送控制平面镜像..."
	$(DOCKER) push $(CONTROLPLANE_IMAGE)
	@echo "✓ 控制平面镜像推送完成"

.PHONY: docker-push-dataplane
docker-push-dataplane:
	@echo "推送数据平面镜像..."
	$(DOCKER) push $(DATAPLANE_IMAGE)
	@echo "✓ 数据平面镜像推送完成"

.PHONY: docker-push-injector
docker-push-injector:
	@echo "推送注入器镜像..."
	$(DOCKER) push $(INJECTOR_IMAGE)
	@echo "✓ 注入器镜像推送完成"

.PHONY: docker-push-latest
docker-push-latest: docker-push
	@echo "标记并推送latest标签..."
	$(DOCKER) tag $(CONTROLPLANE_IMAGE) $(IMAGE_REGISTRY)/controlplane:latest
	$(DOCKER) tag $(DATAPLANE_IMAGE) $(IMAGE_REGISTRY)/dataplane:latest
	$(DOCKER) tag $(INJECTOR_IMAGE) $(IMAGE_REGISTRY)/injector:latest
	$(DOCKER) push $(IMAGE_REGISTRY)/controlplane:latest
	$(DOCKER) push $(IMAGE_REGISTRY)/dataplane:latest
	$(DOCKER) push $(IMAGE_REGISTRY)/injector:latest
	@echo "✓ latest标签推送完成"

# ==================== Kubernetes 目标 ====================

.PHONY: deploy
deploy: deploy-namespace deploy-rbac deploy-etcd deploy-controlplane deploy-injector

.PHONY: deploy-namespace
deploy-namespace:
	@echo "部署Namespace..."
	$(KUBECTL) apply -f $(K8S_DIR)/namespace.yaml

.PHONY: deploy-rbac
deploy-rbac:
	@echo "部署RBAC..."
	$(KUBECTL) apply -f $(K8S_DIR)/serviceaccount.yaml
	$(KUBECTL) apply -f $(K8S_DIR)/clusterrole.yaml
	$(KUBECTL) apply -f $(K8S_DIR)/clusterrolebinding.yaml

.PHONY: deploy-etcd
deploy-etcd:
	@echo "部署etcd..."
	$(KUBECTL) apply -f $(K8S_DIR)/etcd-service.yaml
	$(KUBECTL) apply -f $(K8S_DIR)/etcd-deployment.yaml

.PHONY: deploy-controlplane
deploy-controlplane:
	@echo "部署控制平面..."
	$(KUBECTL) apply -f $(K8S_DIR)/configmap.yaml
	$(KUBECTL) apply -f $(K8S_DIR)/controlplane-service.yaml
	$(KUBECTL) apply -f $(K8S_DIR)/controlplane-deployment.yaml

.PHONY: deploy-injector
deploy-injector:
	@echo "部署Sidecar注入器..."
	$(KUBECTL) apply -f $(K8S_INJECTOR_DIR)/injector-configmap.yaml
	$(KUBECTL) apply -f $(K8S_INJECTOR_DIR)/injector-service.yaml
	$(KUBECTL) apply -f $(K8S_INJECTOR_DIR)/injector-deployment.yaml
	$(KUBECTL) apply -f $(K8S_INJECTOR_DIR)/mutatingwebhook.yaml

.PHONY: undeploy
undeploy: undeploy-injector undeploy-controlplane undeploy-etcd undeploy-rbac undeploy-namespace

.PHONY: undeploy-namespace
undeploy-namespace:
	@echo "删除Namespace..."
	$(KUBECTL) delete -f $(K8S_DIR)/namespace.yaml --ignore-not-found

.PHONY: undeploy-rbac
undeploy-rbac:
	@echo "删除RBAC..."
	$(KUBECTL) delete -f $(K8S_DIR)/clusterrolebinding.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_DIR)/clusterrole.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_DIR)/serviceaccount.yaml --ignore-not-found

.PHONY: undeploy-etcd
undeploy-etcd:
	@echo "删除etcd..."
	$(KUBECTL) delete -f $(K8S_DIR)/etcd-deployment.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_DIR)/etcd-service.yaml --ignore-not-found

.PHONY: undeploy-controlplane
undeploy-controlplane:
	@echo "删除控制平面..."
	$(KUBECTL) delete -f $(K8S_DIR)/controlplane-deployment.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_DIR)/controlplane-service.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_DIR)/configmap.yaml --ignore-not-found

.PHONY: undeploy-injector
undeploy-injector:
	@echo "删除Sidecar注入器..."
	$(KUBECTL) delete -f $(K8S_INJECTOR_DIR)/mutatingwebhook.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_INJECTOR_DIR)/injector-deployment.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_INJECTOR_DIR)/injector-service.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_INJECTOR_DIR)/injector-configmap.yaml --ignore-not-found

.PHONY: deploy-examples
deploy-examples:
	@echo "部署示例服务..."
	$(KUBECTL) apply -f $(K8S_EXAMPLES_DIR)/helloworld-v1.yaml
	$(KUBECTL) apply -f $(K8S_EXAMPLES_DIR)/helloworld-v2.yaml
	$(KUBECTL) apply -f $(K8S_EXAMPLES_DIR)/helloworld-service.yaml
	@echo "✓ 示例服务部署完成"

.PHONY: undeploy-examples
undeploy-examples:
	@echo "卸载示例服务..."
	$(KUBECTL) delete -f $(K8S_EXAMPLES_DIR)/helloworld-service.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_EXAMPLES_DIR)/helloworld-v2.yaml --ignore-not-found
	$(KUBECTL) delete -f $(K8S_EXAMPLES_DIR)/helloworld-v1.yaml --ignore-not-found
	@echo "✓ 示例服务卸载完成"

.PHONY: wait-for-ready
wait-for-ready:
	@echo "等待所有Pod就绪..."
	$(KUBECTL) wait --for=condition=ready pod -l app=etcd -n $(K8S_NAMESPACE) --timeout=120s
	$(KUBECTL) wait --for=condition=ready pod -l app=mesh-controlplane -n $(K8S_NAMESPACE) --timeout=120s
	$(KUBECTL) wait --for=condition=ready pod -l app=mesh-injector -n $(K8S_NAMESPACE) --timeout=120s
	@echo "✓ 所有Pod已就绪"

# ==================== 清理目标 ====================

.PHONY: clean
clean:
	@echo "清理构建产物..."
	rm -rf $(BIN_DIR)
	rm -f $(TEST_OUTPUT) coverage.html
	@echo "✓ 清理完成"

.PHONY: clean-docker
clean-docker:
	@echo "清理Docker镜像..."
	$(DOCKER) rmi -f $(CONTROLPLANE_IMAGE) $(DATAPLANE_IMAGE) $(INJECTOR_IMAGE) || true
	$(DOCKER) rmi -f $(IMAGE_REGISTRY)/controlplane:latest \
		$(IMAGE_REGISTRY)/dataplane:latest \
		$(IMAGE_REGISTRY)/injector:latest || true
	@echo "✓ Docker镜像清理完成"

# ==================== 其他目标 ====================

.PHONY: version
version:
	@echo "项目: $(PROJECT_NAME)"
	@echo "版本: $(VERSION)"
	@echo "提交: $(COMMIT)"
	@echo "构建时间: $(BUILD_TIME)"

.PHONY: generate
generate:
	@echo "生成代码..."
	@if command -v protoc >/dev/null 2>&1; then \
		protoc --go_out=. --go-grpc_out=. api/v1/*.proto; \
		echo "✓ Protobuf代码生成完成"; \
	else \
		echo "警告: 未安装protoc，跳过代码生成"; \
	fi

.PHONY: verify
verify: fmt vet lint test
	@echo "✓ 所有验证检查通过"

.PHONY: run-controlplane
run-controlplane: build-controlplane
	@echo "启动控制平面..."
	./$(CONTROLPLANE_BIN) --config $(CONFIG_DIR)/controlplane.yaml

.PHONY: run-dataplane
run-dataplane: build-dataplane
	@echo "启动数据平面..."
	./$(DATAPLANE_BIN) --config $(CONFIG_DIR)/dataplane.yaml

.PHONY: install-meshctl
install-meshctl: build-meshctl
	@echo "安装meshctl到/usr/local/bin..."
	sudo cp $(MESHCTL_BIN) /usr/local/bin/meshctl
	@echo "✓ meshctl安装完成"

# ==================== 快捷目标 ====================

.PHONY: ci
ci: verify build docker-build

.PHONY: release
release: verify build docker-build docker-push docker-push-latest

.PHONY: local-up
local-up: build deploy wait-for-ready deploy-examples
	@echo "✓ 本地环境启动完成"

.PHONY: local-down
local-down: undeploy-examples undeploy clean
	@echo "✓ 本地环境已关闭"
