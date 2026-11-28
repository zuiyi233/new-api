# LOCAL-ONLY: 前端主力为本地资产 web/default(npm 锁 package-lock.json 维护,构建输出 web/default/dist);
# 保留国内镜像源 ARG(NPM_REGISTRY/GOPROXY)供内网/国内构建
# LOCAL-ADAPT: 国内镜像源(daocloud/aliyun)不透传 Docker Hub 原生 manifest digest,
# 精确 digest 锁定在本机构建不可用;改用 tag 引用(供应链权衡:依赖镜像源完整性)。
FROM node:24-alpine AS builder
ARG NPM_REGISTRY=https://registry.npmmirror.com
ENV npm_config_registry=${NPM_REGISTRY}

WORKDIR /build/web/default
COPY web/default/package.json web/default/package-lock.json ./
RUN npm ci
COPY ./web/default ./
COPY ./VERSION /build/VERSION
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat /build/VERSION) npm run build

FROM golang:1.26.10-alpine AS builder2
ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
# relaykit, tokenkit and pluginkit are local submodules referenced via replace;
# their go.mod files must be present for go mod download to resolve the main
# module graph.
ADD relaykit/go.mod ./relaykit/go.mod
ADD tokenkit/go.mod ./tokenkit/go.mod
ADD pluginkit/go.mod ./pluginkit/go.mod
RUN go mod download

COPY . .
COPY --from=builder /build/web/default/dist ./web/default/dist
RUN go build -pgo="$(go list -m -f '{{.Dir}}' github.com/MoeForge/moejs)/default.pgo" -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
COPY LICENSE NOTICE THIRD-PARTY-LICENSES.md /licenses/
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
