SERVICES := ccm csi ca
BUILD_TARGETS := $(addprefix build-,$(SERVICES))
DEPLOY_TARGETS := $(addprefix deploy-,$(SERVICES))

.PHONY: $(BUILD_TARGETS) $(DEPLOY_TARGETS) build-all deploy-all

REGISTRY ?= ghcr.io/cloud-clo/clo-k8s
TAG ?= dev-$(shell git rev-parse --short=7 HEAD 2>/dev/null || echo local)
IMAGE_PULL_SECRET ?=

RELEASE ?= clo
NAMESPACE ?= kube-system
VALUES_FILE ?= ../values.dev.yaml
CHART_DIR ?= ../helm-charts/cloudprovider
REDEPLOY_AT := $(shell date +%s)
HELM_PULL_SECRET_ARGS := $(if $(IMAGE_PULL_SECRET),--set "global.imagePullSecrets[0].name=$(IMAGE_PULL_SECRET)",)

BUILD_USER ?= 65534:65534
build-csi: BUILD_USER := 0:0

build-all: $(BUILD_TARGETS)

$(BUILD_TARGETS): build-%:
	docker buildx build --platform linux/amd64 --build-arg USER="$(BUILD_USER)" --build-arg SERVICE=$* -t $(REGISTRY)/$*:$(TAG) -f Dockerfile .. --push

$(DEPLOY_TARGETS): deploy-%: build-%
	helm upgrade --install $(RELEASE) $(CHART_DIR) \
		--namespace $(NAMESPACE) \
		-f $(VALUES_FILE) \
		$(HELM_PULL_SECRET_ARGS) \
		--set $*.image.repository=$(REGISTRY)/$* \
		--set $*.image.tag=$(TAG) \
		--set $*.image.pullPolicy=Always \
		--set-string $*.podAnnotations.redeploy-at=$(REDEPLOY_AT)

deploy-all: build-all
	helm upgrade --install $(RELEASE) $(CHART_DIR) \
		--namespace $(NAMESPACE) \
		-f $(VALUES_FILE) \
		$(HELM_PULL_SECRET_ARGS) \
		--set ccm.image.repository=$(REGISTRY)/ccm \
		--set ccm.image.tag=$(TAG) \
		--set ccm.image.pullPolicy=Always \
		--set-string ccm.podAnnotations.redeploy-at=$(REDEPLOY_AT) \
		--set csi.image.repository=$(REGISTRY)/csi \
		--set csi.image.tag=$(TAG) \
		--set csi.image.pullPolicy=Always \
		--set-string csi.podAnnotations.redeploy-at=$(REDEPLOY_AT) \
		--set ca.image.repository=$(REGISTRY)/ca \
		--set ca.image.tag=$(TAG) \
		--set ca.image.pullPolicy=Always \
		--set-string ca.podAnnotations.redeploy-at=$(REDEPLOY_AT)
