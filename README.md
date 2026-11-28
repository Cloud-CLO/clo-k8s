# CLO Kubernetes Cloud Provider

Kubernetes Cloud Provider integration for [CLO.ru](https://clo.ru) (targeting Kubernetes **1.37**) built on the official Go SDK [`github.com/clo-ru/cloapi-go-client/v3`](https://github.com/clo-ru/cloapi-go-client).

## Architecture & Repository Structure

| Path | Description |
|---|---|
| [`ccm/`](docs/ccm.md) | **Cloud Controller Manager** — node lifecycle initialization, node external IP management (`clo.ru/external-ip`), and LoadBalancer reconciliation for `type: LoadBalancer` Services. |
| [`csi/`](docs/csi.md) | **Container Storage Interface** — dynamic provisioning, attachment, expansion, and mounting of CLO block storage volumes. |
| [`ca/`](docs/ca.md) | **Cluster Autoscaler External gRPC Provider** — horizontal node group autoscaling on CLO. |
| [`helm-charts/cloudprovider/`](docs/helm-chart.md) | Umbrella Helm v3/v4 chart bundling `ccm`, `csi`, `ca`, and upstream `cluster-autoscaler` (`externalgrpc`). |
| [`examples/terraform-ha-k8s/`](examples/terraform-ha-k8s/README.md) | Terraform example provisioning a 3-node HA Kubernetes 1.37 cluster on CLO with LBaaS, NAT vRouter, and Kilo CNI. |
| `build/` | Multi-stage `Dockerfile` and `Makefile` for building and deploying container images. |
| `docs/` | Detailed component and Helm chart documentation. |

## Documentation

* [Cloud Controller Manager (CCM)](docs/ccm.md)
* [CSI Driver (CSI)](docs/csi.md)
* [Cluster Autoscaler Provider (CA)](docs/ca.md)
* [Helm Chart Reference](docs/helm-chart.md)
* [Terraform HA Kubernetes Example](examples/terraform-ha-k8s/README.md)
* [Agent & Contributor Guide](AGENTS.md)

---

## Quick Start (Terraform)

To provision a 3-control-plane HA Kubernetes cluster in a new isolated CLO project (`k8s-project`), set your CLO API token and apply the Terraform configuration:

```bash
cd examples/terraform-ha-k8s
export TF_VAR_clo_api_token="<your-clo-api-token>"
terraform init
terraform apply
```

Terraform provisions the project, NAT vRouter, SSH keypair, 3 control-plane instances, internal and external API LoadBalancers (`:6443`), bootstraps the OS (`k8s-1.37.sh --cloud-provider=external`), initializes the HA `kubeadm` cluster, installs Kilo CNI, and deploys the `cloudprovider` OCI Helm chart. See [`examples/terraform-ha-k8s/README.md`](examples/terraform-ha-k8s/README.md) for details.

---

## Installing into an Existing Cluster (Helm OCI)

### 1. Prepare the Namespace

The CSI Node DaemonSet and CCM (`hostNetwork: true`) require the `privileged` Pod Security Admission profile in `kube-system`:

```bash
kubectl label --overwrite ns kube-system pod-security.kubernetes.io/enforce=privileged
```

### 2. Install the Chart

The umbrella chart is published to GitHub Container Registry as an OCI artifact and includes `clo-ccm`, `clo-csi`, `clo-ca`, and `cluster-autoscaler`:

```bash
helm upgrade --install clo oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider \
  --version 0.1.0 \
  --namespace kube-system \
  --set global.cloudConfig.apiToken="<clo-api-token>" \
  --set global.cloudConfig.projectID="<clo-project-uuid>" \
  --set global.cloudConfig.clusterID="<cluster-id>" \
  --set global.cloudConfig.controlPlaneEndpoint="<internal-api-lb-ip>" \
  --set ccm.args.clusterName="<cluster-name>" \
  --set cluster-autoscaler.autoDiscovery.clusterName="<cluster-name>"
```

### Key `values.yaml` Parameters

| Parameter | Description | Default |
|---|---|---|
| `global.cloudConfig.apiToken` | Bearer token for the CLO API | `""` |
| `global.cloudConfig.apiUrl` | CLO API base URL | `"https://api.clo.ru"` |
| `global.cloudConfig.projectID` | CLO project UUID | `""` |
| `global.cloudConfig.clusterID` | Cluster identifier | `""` |
| `global.cloudConfig.bootstrapUrl` | Worker node bootstrap script URL (used by CA) | `"http://rep.clo.ru/recipe/k8s-1.37.sh"` |
| `global.cloudConfig.autoscalerImageDistribution` | OS distribution for dynamic image lookup in CA | `"ubuntu"` |
| `global.cloudConfig.autoscalerImageVersion` | OS version for dynamic image lookup in CA | `"26"` |
| `global.cloudConfig.autoscalerImageID` | Optional OS image UUID override (bypasses OS lookup) | `""` |
| `global.cloudConfig.controlPlaneEndpoint` | Internal API LoadBalancer IP/host (without port) | `""` |
| `global.imagePullSecrets` | List of existing `imagePullSecrets` for `ccm`, `csi`, and `ca` pods | `[]` |
| `global.imagePullSecret.create` | Create a `kubernetes.io/dockerconfigjson` Secret in `kube-system` | `false` |
| `global.imagePullSecret.name` | Name of the created pull Secret | `"clo-registry-cred"` |
| `global.imagePullSecret.registry` | Private registry hostname (when `create: true`) | `""` |
| `global.imagePullSecret.username` | Private registry username (when `create: true`) | `""` |
| `global.imagePullSecret.password` | Private registry password/token (when `create: true`) | `""` |
| `ccm.args.clusterCIDR` | Pod network CIDR | `"10.42.0.0/16"` |
| `cluster-autoscaler.enabled` | Enable deployment of Kubernetes Cluster Autoscaler | `true` |

See [`docs/helm-chart.md`](docs/helm-chart.md) for the full chart reference.

---

## `kubeadm` and Networking Requirements

### `kubeadm` Configuration

All nodes must run `kubelet` and `kube-controller-manager` with `--cloud-provider=external`. Recommended initialization template:

```yaml
apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: "<node-internal-ip>"
  bindPort: 6443
nodeRegistration:
  kubeletExtraArgs:
    - name: cloud-provider
      value: external
    - name: node-ip
      value: "<node-internal-ip>"
---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
controlPlaneEndpoint: "<internal-lb-ip>:6443"
apiServer:
  certSANs:
    - "<internal-lb-ip>"
    - "<external-lb-ip>"
    - "<node-internal-ip>"
    - "kubernetes"
    - "kubernetes.default"
    - "kubernetes.default.svc"
    - "kubernetes.default.svc.cluster.local"
controllerManager:
  extraArgs:
    - name: cloud-provider
      value: external
etcd:
  local:
    extraArgs:
      - name: advertise-client-urls
        value: "https://<node-internal-ip>:2379"
      - name: initial-advertise-peer-urls
        value: "https://<node-internal-ip>:2380"
      - name: listen-client-urls
        value: "https://<node-internal-ip>:2379"
      - name: listen-peer-urls
        value: "https://<node-internal-ip>:2380"
networking:
  serviceSubnet: "10.43.0.0/16"
  podSubnet: "10.42.0.0/16"
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
cgroupDriver: systemd
```

### Networking & Kilo CNI

* For compatibility with CLO Contrail SDN when using Kilo CNI, pass `--encapsulate=always` (see [`examples/terraform-ha-k8s/manifests/kilo.yaml`](examples/terraform-ha-k8s/manifests/kilo.yaml)).
* For nodes behind NAT, enable persistent keepalive:
  ```bash
  kubectl annotate node <node-name> kilo.squat.ai/persistent-keepalive="25" --overwrite
  ```

### External IPs & Non-CLO Nodes

* **Worker external IPs:** Managed via the `clo.ru/external-ip=true` annotation (see [`docs/ccm.md`](docs/ccm.md)).
* **Excluding non-CLO nodes from LoadBalancers:**
  ```bash
  kubectl label node <node-name> node.kubernetes.io/exclude-from-external-load-balancers=true
  ```

---

## Development, Testing & Releases

### Release Process & Compatibility (GitHub Actions)

Releases follow a **build-once, promote-by-digest** model. Maintainers first verify a CI dev build (`0.0.0-dev.<short_sha>`) in a test cluster, and then tag that exact commit (`v*.*.*`) on `main` or `release-*`, which triggers [`.github/workflows/release.yml`](.github/workflows/release.yml):
1. Runs `gofmt`, `go vet ./...`, and `go test -race ./...`.
2. **Retags (promotes)** the exact already-tested `ghcr.io/cloud-clo/clo-k8s/{ccm,csi,ca}:dev-<short_sha>` container images by SHA256 digest (without rebuilding) to `:<tag>` (plus `:latest` only for the highest stable `vX.Y.Z` release).
3. Updates `appVersion`, packages and pushes the OCI chart `oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider` (`X.Y.Z`), and creates a GitHub Release containing promoted image digests and a **Compatibility Matrix** (target Kubernetes version, `cloapi-go-client` version, and `cluster-autoscaler` version).

* **Multiple Kubernetes versions:** `main` targets the latest Kubernetes release (`1.37`) and produces `vX.Y.Z` tags. Older Kubernetes minor versions are maintained on dedicated `release-k8s-<minor>` branches (e.g., `release-k8s-1.36`, `release-k8s-1.35`, `release-k8s-1.34`) with pinned `k8s.io/*` dependencies, CSI sidecars, and `cluster-autoscaler` tags, released as `vX.Y.Z-k8s<minor>` (for example `--version 1.0.0-k8s1.36`).
* **Backporting patches:** Fixes always land in `main` first and are backported to `release-v*` or `release-k8s-*` branches by adding a `backport <branch>` label (handled by [`.github/workflows/backport.yml`](.github/workflows/backport.yml)).

### Dev Builds (`dev-<short_sha>`) & Test Cluster Deployment

#### 1. Local Values File (`values.dev.yaml`)

Never store API tokens or project UUIDs in scripts or tracked files. Create an untracked `values.dev.yaml` file at the repository root (ignored by `.gitignore`):

```yaml
global:
  cloudConfig:
    apiToken: "<clo-api-token>"
    projectID: "<clo-project-uuid>"
    clusterID: "<cluster-id>"
    controlPlaneEndpoint: "<internal-api-lb-ip>"
ccm:
  args:
    clusterName: "<cluster-name>"
cluster-autoscaler:
  autoDiscovery:
    clusterName: "<cluster-name>"
```

#### 2. Local Build & Deploy (Before Merging to `main`)

Before deploying, always verify your active `kubectl` context (never target `prod`) and ensure chart dependencies are built:

```bash
kubectl config current-context
helm dependency build helm-charts/cloudprovider
```

Build, push, and deploy one component or all three via `build/Makefile`:

```bash
# Build and deploy only CCM (or deploy-csi / deploy-ca)
make -C build deploy-ccm

# Build and deploy all components (ccm, csi, ca)
make -C build deploy-all

# From a fork or private registry, override REGISTRY (and optionally IMAGE_PULL_SECRET / TAG / VALUES_FILE):
make -C build deploy-ccm REGISTRY=ghcr.io/<your-github-user>/clo-k8s IMAGE_PULL_SECRET=regcred
```

`Makefile` builds images tagged `dev-<short_sha>`, pushes them to the registry, and runs `helm upgrade --install` with `pullPolicy=Always` and `podAnnotations.redeploy-at=<timestamp>` so pods restart cleanly even when reusing the same tag.

**Using a private container registry:**
1. Authenticate locally for pushing images (`docker login <registry>`).
2. Create a `docker-registry` Secret in `kube-system` and reference it in `values.dev.yaml` (or pass `IMAGE_PULL_SECRET=<name>` to `make`):
   ```bash
   kubectl create secret docker-registry regcred \
     --namespace kube-system \
     --docker-server=<registry> \
     --docker-username=<username> \
     --docker-password=<token>
   ```
   ```yaml
   global:
     imagePullSecrets:
       - name: regcred
   ```
   Alternatively, let the chart create the Secret by setting `global.imagePullSecret.create: true` (`registry`, `username`, `password`).
   If `cluster-autoscaler` is also mirrored to a private registry, set `cluster-autoscaler.image.pullSecrets: ["regcred"]`.

#### 3. Deploying CI Dev Builds (After Merging to `main` or `release-*`)

Workflow [`.github/workflows/dev-build.yml`](.github/workflows/dev-build.yml) runs on pushes to `main` and `release-*` (or `workflow_dispatch`) and publishes:
* Container images `ghcr.io/cloud-clo/clo-k8s/{ccm,csi,ca}:dev-<short_sha>` (plus `:dev` on `main`)
* OCI Helm chart version `0.0.0-dev.<short_sha>`

Deploy a CI dev build to a test cluster:

```bash
helm upgrade --install clo oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider \
  --version 0.0.0-dev.<short_sha> \
  --namespace kube-system \
  -f values.dev.yaml
```

### Local Verification & Image Builds

```bash
# Go formatting, static analysis, and tests
gofmt -w .
test -z "$(gofmt -l .)"
go vet ./...
go test -race ./...

# Helm chart validation
helm dependency build helm-charts/cloudprovider
helm lint helm-charts/cloudprovider

# Build and push images only (defaults: REGISTRY=ghcr.io/cloud-clo/clo-k8s, TAG=dev-<short_sha>)
make -C build build-ccm build-csi build-ca
```

### Contributing

External contributions are accepted **only into `main`** via Pull Requests and must follow [Conventional Commits](https://www.conventionalcommits.org/). See [`AGENTS.md`](AGENTS.md) for full contributor and documentation guidelines.

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
