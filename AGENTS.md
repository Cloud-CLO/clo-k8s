# Agent & Contributor Guide

This document describes the structure, architecture, development workflow, and contributor guidelines for the `clo-k8s` repository — the Kubernetes Cloud Provider implementation for CLO.ru.

## Repository Structure

* `ca/` — Cluster Autoscaler External gRPC Provider:
  * `cmd/server/`: Entrypoint (`main.go`).
  * `internal/`: Core logic (gRPC server, config, CLO API integration).
  * `pkg/externalgrpc/`: Generated Go code from protobuf.
  * `proto/`: Protobuf API definitions.
* `ccm/` — Cloud Controller Manager (`cloud-provider` implementation):
  * `cmd/ccm/`: Entrypoint (`main.go`).
  * `internal/cloudprovider/`: Implementation of the Kubernetes `cloud-provider` interface.
  * `internal/controllers/`: Custom controllers (`label-reconciler`, `node-ip-controller`).
* `csi/` — Container Storage Interface driver:
  * `cmd/csi/`: Entrypoint (`main.go`).
  * `internal/driver/`: CSI driver services (`Identity`, `Controller`, `Node`).
* `pkg/util/klogadapter/` — Shared logging adapter.
* `docs/` — Component and Helm chart documentation (`ccm.md`, `csi.md`, `ca.md`, `helm-chart.md`).
* `helm-charts/cloudprovider/` — Umbrella Helm chart combining `ccm`, `csi`, `ca`, and upstream `cluster-autoscaler` (`9.60.1`).
* `examples/terraform-ha-k8s/` — Terraform example for provisioning an HA Kubernetes cluster on CLO.ru (project, NAT vRouter, internal LBaaS, control-plane nodes, bootstrap, and Helm installation).
* `build/` — Multi-service `Dockerfile` and `Makefile` for building and deploying container images.
* `.github/workflows/` — GitHub Actions CI/CD workflows (`ci.yml`, `backport.yml`, `dev-build.yml`, `release.yml`).
* `.gemini/` — Gemini Code Assist PR review configuration (`config.yaml`, `styleguide.md`).

## Tech Stack

* **Language:** Go `1.26` (`go.mod`)
* **Kubernetes:** `k8s.io/*` `v0.37.3` (targeting Kubernetes `1.37`)
* **Cloud SDK:** `github.com/clo-ru/cloapi-go-client/v3`
* **RPC:** gRPC & Protobuf (CSI and Cluster Autoscaler External gRPC Provider)
* **Packaging & IaC:** Helm v3/v4 (OCI registry `oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider`) and Terraform

## Architecture

The project consists of three core components integrating Kubernetes with CLO.ru cloud infrastructure:

1. **CCM (Cloud Controller Manager)**:
   * Manages node lifecycle (initialization, deletion, node addresses), node external IPs (`clo.ru/external-ip`), and cloud LoadBalancers.
   * Implements the Kubernetes `cloud-provider` interface.

2. **CSI (Container Storage Interface)**:
   * Manages block storage volumes (creation, deletion, attach/detach, formatting, mounting).
   * Exposes three gRPC services:
     * **Identity**: Driver metadata and capabilities (`com.clo.csi.driver`).
     * **Controller**: Volume lifecycle operations (`CreateVolume`, `DeleteVolume`, `ControllerPublishVolume`, etc.).
     * **Node**: Node-local staging, formatting, and mounting operations.

3. **CA (Cluster Autoscaler External gRPC Provider)**:
   * Implements the Cluster Autoscaler External gRPC Provider interface (`NodeGroups`, `NodeGroupTargetSize`, `NodeGroupIncreaseSize`, `NodeGroupDeleteNodes`).
   * Dynamically resolves the node OS image via the CLO API using `autoscalerImageDistribution` (default `"ubuntu"`) and `autoscalerImageVersion` (default `"26"`), with an optional `autoscalerImageID` UUID override.

### Deployment (Helm)

All components are deployed via the unified umbrella Helm chart `helm-charts/cloudprovider`, which bundles:
* `ccm`
* `csi`
* `ca`
* `cluster-autoscaler`

Cloud credentials and settings are configured under `global.cloudConfig` in `values.yaml`, stored in the `cloud-config` Secret in `kube-system`, and mounted into pods.

## Contributor Guidelines & Development Workflow

### Branching & Pull Requests

* All contributions are accepted **only into `main`** via Pull Requests:
  * Organization members (`Cloud-CLO`) work in feature/fix branches within the repository and open PRs into `main`.
  * External contributors work from **forks** and open PRs into `main`.
* Both `main` and `release-*` branches are protected by GitHub Rulesets (`Protect main and release branches`): direct pushes, force-pushes, and branch deletions are blocked.
* Fill out `.github/PULL_REQUEST_TEMPLATE.md` when opening a PR. Every PR must pass all required status checks in `.github/workflows/ci.yml`: `go` (`gofmt`, `go vet ./...`, `go test -race ./...`, binary builds), `lint` (`golangci-lint`), `helm`, `terraform`, and `pr-title` (Conventional Commits).

### Code Review

* **Automated AI review (Gemini Code Assist):** Automatically posts a PR summary and inline review comments on opened PRs (including forks) using `.gemini/config.yaml` and `.gemini/styleguide.md` (`MEDIUM` severity threshold). You can re-trigger a review with `/gemini review` or ask follow-up questions with `@gemini-code-assist`.
* **Human approval:** Merging into `main` or `release-*` requires at least **1 approving review** from a maintainer; stale approvals are automatically dismissed when new commits are pushed.
* **Expectations for contributors and AI agents:** Ensure all CI checks are green and address review comments from both Gemini Code Assist and maintainers before requesting final approval.

### Conventional Commits (Mandatory)

* All commits (and PR titles) **must** follow [Conventional Commits](https://www.conventionalcommits.org/):
  `<type>(<optional scope>): <description>`
* Allowed types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `ci`, `build`, `perf`.
* Examples:
  * `feat(ca): resolve OS image by distribution and version`
  * `fix(ccm): reconcile load balancer listeners`
  * `docs: update Helm values reference`

### Documentation & Code Hygiene (Mandatory)

* All repository documentation (`README.md`, `docs/*`, `examples/*/README.md`), **code comments, commit messages, and PR descriptions must be written in English**.
* Any change affecting behavior, configuration, CLI flags, Kubernetes annotations/labels, or Helm values of `ccm`, `csi`, `ca`, or `helm-charts/cloudprovider` **must** update the corresponding document under `docs/` (`docs/ccm.md`, `docs/csi.md`, `docs/ca.md`, `docs/helm-chart.md`) and `README.md` when applicable.
* Preserve LF line endings across all text files (`.gitattributes`).

### Development Builds & Test Cluster Deployment

* **Local dev values (`values.dev.yaml`):** Never store tokens or project UUIDs in scripts or tracked files. Keep cluster-specific overrides in an untracked `values.dev.yaml` file at the repository root (ignored by `.gitignore`).
* **Local build & deploy (before merging to `main`):**
  1. Verify the active Kubernetes context (`kubectl config current-context`) and ensure chart dependencies are built (`helm dependency build helm-charts/cloudprovider`).
  2. Build, push, and roll out changes via `build/Makefile`:
     ```bash
     make -C build deploy-ccm   # or deploy-csi / deploy-ca / deploy-all
     # From a fork or private registry:
     make -C build deploy-ccm REGISTRY=ghcr.io/<your-github-user>/clo-k8s IMAGE_PULL_SECRET=regcred
     ```
     The `deploy-*` targets run `helm upgrade --install` with `pullPolicy=Always` and `podAnnotations.redeploy-at=<timestamp>` so pods restart cleanly even when reusing the same `dev-<short_sha>` tag.
* **Private registries:** Set `global.imagePullSecrets` (e.g. `- name: regcred` or `IMAGE_PULL_SECRET=regcred` in `make`) or enable `global.imagePullSecret.create: true` (`registry`, `username`, `password`) to create a `kubernetes.io/dockerconfigjson` Secret in `kube-system` and attach it to `ccm`, `csi`, and `ca` pods. For a mirrored `cluster-autoscaler` image, set `cluster-autoscaler.image.pullSecrets`.
* **Image-only builds:** `make -C build build-ccm build-csi build-ca` (defaults to `REGISTRY=ghcr.io/cloud-clo/clo-k8s` and `TAG=dev-<short_sha>`).
* **CI dev builds (after merging to `main` or `release-*`):** Pushes to `main` and `release-*` trigger `.github/workflows/dev-build.yml`, which runs tests and publishes immutable dev container images (`ghcr.io/cloud-clo/clo-k8s/<service>:dev-<short_sha>`, plus `:dev` on `main`) and a dev OCI Helm chart (`0.0.0-dev.<short_sha>`), deployable for verification via:
  ```bash
  helm upgrade --install clo oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider \
    --version 0.0.0-dev.<short_sha> \
    --namespace kube-system \
    -f values.dev.yaml
  ```

### Release Process & Backports

* Releases follow a **build-once, promote-by-digest** workflow:
  1. Merge changes into `main` (or backport into `release-*`) and wait for `.github/workflows/dev-build.yml` to publish `dev-<short_sha>` images and `0.0.0-dev.<short_sha>`.
  2. Verify `0.0.0-dev.<short_sha>` in a test cluster.
  3. A maintainer/admin tags **that exact tested commit** with `vX.Y.Z` (or `vX.Y.Z-k8s<minor>`), protected by the `Protect release tags` Ruleset.
* Pushing a `v*.*.*` tag triggers `.github/workflows/release.yml`, which runs tests, **retags (promotes) the already-tested `:dev-<short_sha>` images by SHA256 digest using `crane tag`** (no rebuild) to `:vX.Y.Z` (and `:latest` only when the tag is the highest `vX.Y.Z` SemVer release without suffixes), packages and pushes the Helm chart (`X.Y.Z`) to `oci://ghcr.io/cloud-clo/clo-k8s/charts`, and creates a GitHub Release with promoted digests, a Kubernetes/CLO SDK compatibility matrix, and generated release notes.
* **Release branches, Kubernetes compatibility & backports:**
  * `main` tracks the latest target Kubernetes minor version (currently `1.37`) and produces `vX.Y.Z` releases.
  * Older Kubernetes minor versions are maintained on dedicated `release-k8s-<minor>` branches (e.g., `release-k8s-1.34`) with pinned `go.mod`/`go.sum` (`k8s.io/*`), CSI sidecar versions, `cluster-autoscaler.image.tag`, and `bootstrapUrl` (e.g., `k8s-1.34.sh`); releases from these branches are tagged `vX.Y.Z-k8s<minor>` and never overwrite `:latest`.
  * **Backport workflow:**
    1. Merge the fix into `main` first.
    2. A maintainer adds a `backport <branch>` label (e.g., `backport release-k8s-1.34` or `backport release-v1`) before or after merge.
    3. `.github/workflows/backport.yml` (`korthout/backport-action@v5` using `BACKPORT_TOKEN`) cherry-picks the PR and opens a Backport PR targeting `<branch>` with a Conventional Commit-compatible title (if cherry-pick conflicts occur, the bot posts manual resolution commands on the source PR).
    4. Once CI checks (`go`, `lint`, `helm`, `terraform`, `pr-title`) and review pass, merge the Backport PR and tag the patch release.

### Pre-PR Verification

* **Go:**
  ```bash
  gofmt -w .
  test -z "$(gofmt -l .)"
  go vet ./...
  go test -race ./...
  go build -o /dev/null ./ccm/cmd/ccm
  go build -o /dev/null ./csi/cmd/csi
  go build -o /dev/null ./ca/cmd/server
  # Optional locally if golangci-lint built with Go 1.26+ is installed (always enforced in CI):
  golangci-lint run ./...
  ```
* **Helm** (when modifying charts):
  ```bash
  helm lint helm-charts/cloudprovider
  helm template clo helm-charts/cloudprovider
  ```
* **Terraform** (when modifying `examples/terraform-ha-k8s/`):
  ```bash
  cd examples/terraform-ha-k8s && terraform fmt -check && terraform validate
  ```

## Infrastructure & Local Testing

* **Kubernetes Context Safety:** Always check `kubectl config current-context` before running `kubectl`. Use only a dedicated development/test cluster context.
* **Namespace:** Deploy all components (`ccm`, `csi`, `ca`, `cluster-autoscaler`) into `kube-system`.
* **Scheduling:** Cloud provider components must be able to run on `control-plane` nodes during cluster bootstrap when worker nodes do not exist yet. Manifests and charts must include `nodeSelector` and `tolerations` for `node-role.kubernetes.io/control-plane` and `node.cloudprovider.kubernetes.io/uninitialized`.
* **Cleanup:** Always remove temporary test resources after verification.
