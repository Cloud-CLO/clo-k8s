# CLO Cloud Provider Helm Chart

`helm-charts/cloudprovider` is an umbrella Helm v3/v4 chart that deploys the complete CLO Kubernetes integration stack into `kube-system`:

* `ccm` — CLO Cloud Controller Manager
* `csi` — CLO CSI Driver (Controller + Node DaemonSet + `clo-storage` StorageClass)
* `ca` — CLO Cluster Autoscaler External gRPC Provider
* `cluster-autoscaler` (`9.60.1`) — upstream Kubernetes Cluster Autoscaler configured with `cloudProvider: externalgrpc`

## Prerequisites

Because the CSI Node DaemonSet mounts host block devices and CCM uses `hostNetwork: true`, `kube-system` must enforce the `privileged` Pod Security Admission profile:

```bash
kubectl label --overwrite ns kube-system pod-security.kubernetes.io/enforce=privileged
```

## Installation (OCI Registry)

Charts are published to GitHub Container Registry. Use `X.Y.Z` for the latest target Kubernetes version (`1.37`) or `X.Y.Z-k8s<minor>` (e.g., `1.0.0-k8s1.36`) for older Kubernetes minor versions maintained on `release-k8s-<minor>` branches:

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

## `values.yaml` Reference

### Global Cloud Configuration (`global.cloudConfig`)

| Parameter | Description | Default |
|---|---|---|
| `global.cloudConfig.configPath` | Mount path for `cloud.conf` inside containers | `"/etc/kubernetes/cloud-config"` |
| `global.cloudConfig.secretName` | Name of the Kubernetes Secret storing `cloud.conf` | `"cloud-config"` |
| `global.cloudConfig.secretKey` | Key inside the Secret | `"cloud.conf"` |
| `global.cloudConfig.apiToken` | CLO API Bearer token | `""` |
| `global.cloudConfig.apiUrl` | CLO API base URL | `"https://api.clo.ru"` |
| `global.cloudConfig.httpTimeout` | HTTP timeout in seconds | `120` |
| `global.cloudConfig.projectID` | CLO project UUID | `""` |
| `global.cloudConfig.clusterID` | Kubernetes cluster identifier | `""` |
| `global.cloudConfig.bootstrapUrl` | Worker node bootstrap script URL (used by `ca`) | `"http://rep.clo.ru/recipe/k8s-1.37.sh"` |
| `global.cloudConfig.autoscalerImageDistribution` | OS distribution for dynamic image lookup in `ca` | `"ubuntu"` |
| `global.cloudConfig.autoscalerImageVersion` | OS version for dynamic image lookup in `ca` | `"26"` |
| `global.cloudConfig.autoscalerImageID` | Optional OS image UUID override (bypasses OS lookup) | `""` |
| `global.cloudConfig.controlPlaneEndpoint` | Internal API LoadBalancer IP/host (without port) | `""` |

### Private Registry Configuration (`global.imagePullSecrets` / `global.imagePullSecret`)

| Parameter | Description | Default |
|---|---|---|
| `global.imagePullSecrets` | List of existing pull secrets attached to `ccm`, `csi`, and `ca` pods (accepts `{ name: "regcred" }` or `"regcred"`) | `[]` |
| `global.imagePullSecret.create` | Create a `kubernetes.io/dockerconfigjson` Secret in `kube-system` | `false` |
| `global.imagePullSecret.name` | Name of the created pull Secret | `"clo-registry-cred"` |
| `global.imagePullSecret.registry` | Private registry hostname (required when `create: true`) | `""` |
| `global.imagePullSecret.username` | Registry username (required when `create: true`) | `""` |
| `global.imagePullSecret.password` | Registry password or token (required when `create: true`) | `""` |
| `global.imagePullSecret.email` | Optional registry account email | `""` |

Using an existing Secret created with `kubectl`:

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

When deploying via `build/Makefile`, pass `IMAGE_PULL_SECRET=regcred` to inject `global.imagePullSecrets[0].name=regcred`. If `cluster-autoscaler` is also mirrored to a private registry, set `cluster-autoscaler.image.pullSecrets: ["regcred"]`.

### Subchart Highlights

* **CCM (`ccm.*`)**: `ccm.args.clusterCIDR` (`"10.42.0.0/16"`), `ccm.args.clusterName` (`"my-cluster"`), `ccm.args.allocateNodeCIDRs` (`true`), `ccm.args.configureCloudRoutes` (`false`).
* **CSI (`csi.*`)**: `csi.storageClass.create` (`true`), `csi.storageClass.name` (`"clo-storage"`), `csi.storageClass.reclaimPolicy` (`"Delete"`), `csi.storageClass.allowVolumeExpansion` (`true`).
* **CA (`ca.*`)**: `ca.enabled` (`true`), `ca.service.port` (`8086`), `ca.grpcConfigName` (`"ca-grpc-config"`).
* **Cluster Autoscaler (`cluster-autoscaler.*`)**: `cluster-autoscaler.enabled` (`true`), `cluster-autoscaler.image.tag` (`"v1.37.0"`), `cluster-autoscaler.autoDiscovery.clusterName` (`"my-cluster"`).

## Control-Plane Scheduling

During cluster bootstrap, worker nodes may not exist yet. All control-plane components (`ccm`, `csi-controller`, `ca`, `cluster-autoscaler`) include `nodeSelector: { node-role.kubernetes.io/control-plane: "" }` and tolerations for `node-role.kubernetes.io/control-plane`, `node-role.kubernetes.io/master`, and `node.cloudprovider.kubernetes.io/uninitialized`.

## Linting & Local Rendering

```bash
helm dependency build helm-charts/cloudprovider
helm lint helm-charts/cloudprovider
helm template clo helm-charts/cloudprovider
```
