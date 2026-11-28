# CLO Cluster Autoscaler External gRPC Provider (CA)

`ca/` implements the Kubernetes Cluster Autoscaler External gRPC Provider (`externalgrpc`) for [CLO.ru](https://clo.ru).

## Overview & Integration

`clo-ca` runs in `kube-system` on `control-plane` nodes and listens on TCP port `8086` (`--port=8086`) with gRPC keepalive parameters (`Time=10s`, `Timeout=5s`, `MaxConnectionIdle=5m`).

The upstream `cluster-autoscaler` subchart (`--cloud-provider=externalgrpc`) connects to `clo-ca` via the `ca-grpc-config` ConfigMap (`--cloud-config=/etc/config/external-grpc.yaml`).

### Implemented gRPC Methods

* `NodeGroups` / `NodeGroupForNode`
* `NodeGroupTargetSize`
* `NodeGroupIncreaseSize`
* `NodeGroupDeleteNodes`
* `NodeGroupTemplateNodeInfo`

Currently supported node group profile: `4vCPU-4GB` (`4` vCPU, `4096` MiB total RAM, `3386` MiB allocatable RAM), provisioning worker nodes with the `k8s-worker-` name prefix. Node group metadata and target sizes are cached (`cacheTTL=10m`, `targetSizeCacheTTL=15s`, `errorCacheTTL=1m`).

## Dynamic OS Image Resolution

When `NodeGroupIncreaseSize` creates new worker nodes, `clo-ca` determines the CLO OS image ID as follows:

1. If `autoscalerImageID` is set in `cloud-config`, that UUID is used directly.
2. Otherwise, `clo-ca` queries `ProjectImagesListWithResponse` in the CLO API and matches against `operation_system.distribution` and `operation_system.version`:
   * `autoscalerImageDistribution` (default `"ubuntu"`)
   * `autoscalerImageVersion` (default `"26"`)
3. Exact version matches are preferred; if none is found, minor-version prefix matches (e.g., `"26"` matching `"26.04"` or vice versa) are used as a fallback.

## Worker Node Bootstrap Flow

During scale-up, `clo-ca`:
1. Reuses a valid `bootstrap-token-*` Secret in `kube-system` (ensuring `system:bootstrappers:kubeadm:default-node-token` in `auth-extra-groups`) or creates a new bootstrap token.
2. Generates cloud-init `user_data` that downloads `bootstrapUrl` (default `http://rep.clo.ru/recipe/k8s-1.37.sh`) and runs `kubeadm join <controlPlaneEndpoint>:6443 --token <token> --discovery-token-unsafe-skip-ca-verification`.
3. Creates the CLO server with the resolved OS image and cloud-init payload.

## Configuration

`ca` reads its configuration from `--cloud-config` (default `/etc/kubernetes/cloud-config`):

```yaml
apiToken: "<clo-api-token>"
apiUrl: "https://api.clo.ru"
httpTimeout: 120
projectID: "<clo-project-uuid>"
clusterID: "<cluster-id>"
bootstrapUrl: "http://rep.clo.ru/recipe/k8s-1.37.sh"
autoscalerImageID: ""
autoscalerImageDistribution: "ubuntu"
autoscalerImageVersion: "26"
controlPlaneEndpoint: "<internal-api-lb-ip>"
```

## Protobuf, Building & Testing

```bash
# Regenerate gRPC Go code (requires protoc, protoc-gen-go, protoc-gen-go-grpc)
make -C ca proto

# Run tests
go vet ./ca/...
go test -race ./ca/...

# Build binary
go build -o ca-server ./ca/cmd/server

# Build and push container image
make -C build build-ca
```
