# CLO Container Storage Interface (CSI) Driver

`csi/` implements the Kubernetes CSI driver (`com.clo.csi.driver`) for dynamic block storage provisioning on [CLO.ru](https://clo.ru).

## Overview & gRPC Services

The driver exposes three standard CSI gRPC services from `csi/internal/driver/`:

* **Identity (`identity.go`)**: Reports driver name (`com.clo.csi.driver`), version, and `CONTROLLER_SERVICE` capability, and handles liveness `Probe`.
* **Controller (`controller.go`)**: Manages CLO block volumes (`CreateVolume`, `DeleteVolume`, `ControllerPublishVolume`, `ControllerUnpublishVolume`, volume expansion).
* **Node (`node.go`)**: Handles node-local staging, formatting, mounting, and unmounting (`NodeStageVolume`, `NodeUnstageVolume`, `NodePublishVolume`, `NodeUnpublishVolume`).

## Deployment Architecture

The umbrella Helm chart deploys CSI in `kube-system` as two workloads:
* **Controller (`Deployment`)**: Scheduled on `control-plane` nodes (`node-role.kubernetes.io/control-plane`). Runs `clo-csi` alongside Kubernetes `v1.37` CSI sidecars:
  * `csi-provisioner:v6.4.1`
  * `csi-attacher:v4.13.1`
  * `csi-resizer:v2.3.1`
  * `csi-snapshotter:v8.7.1`
  * `livenessprobe:v2.20.1`
* **Node (`DaemonSet`)**: Runs privileged on all cluster nodes with `hostNetwork: true` and `csi-node-driver-registrar:v2.18.1`.

Because the Node DaemonSet requires privileged access to mount block devices on hosts, `kube-system` must have the `privileged` Pod Security Admission label:

```bash
kubectl label --overwrite ns kube-system pod-security.kubernetes.io/enforce=privileged
```

## StorageClass

By default, the Helm chart creates a `StorageClass` named `clo-storage` with:
* `provisioner: com.clo.csi.driver`
* `reclaimPolicy: Delete`
* `volumeBindingMode: Immediate`
* `allowVolumeExpansion: true`

## Configuration

The CSI binary accepts `--cloud-config` (default `/etc/kubernetes/cloud-config`) and reads the Unix domain socket path from `CSI_ENDPOINT`:

```yaml
apiToken: "<clo-api-token>"
apiUrl: "https://api.clo.ru"
httpTimeout: 120
projectID: "<clo-project-uuid>"
clusterID: "<cluster-id>"
```

## Protobuf, Building & Testing

```bash
# Regenerate gRPC Go code (requires protoc, protoc-gen-go, protoc-gen-go-grpc)
make -C csi proto

# Run tests
go vet ./csi/...
go test -race ./csi/...

# Build binary
go build -o csi-driver ./csi/cmd/csi

# Build and push container image
make -C build build-csi
```
