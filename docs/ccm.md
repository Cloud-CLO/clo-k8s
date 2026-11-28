# CLO Cloud Controller Manager (CCM)

`ccm/` implements the Kubernetes `cloud-provider` interface and custom node controllers for [CLO.ru](https://clo.ru).

## Overview & Controllers

`clo-ccm` runs the following controllers in `kube-system` (on `control-plane` nodes):

* **`cloud-node-controller`**: Initializes nodes with cloud metadata (`ProviderID`, internal/external addresses, region/host labels) and removes the `node.cloudprovider.kubernetes.io/uninitialized` taint.
* **`cloud-node-lifecycle-controller`**: Removes Kubernetes `Node` objects when the backing server no longer exists in CLO.
* **`service-controller`**: Provisions and reconciles CLO LoadBalancers for Kubernetes Services of `type: LoadBalancer`.
* **`route-controller`**: Standard `cloud-provider` route controller slot (disabled by default via `--configure-cloud-routes=false` when using CNI overlay such as Kilo).
* **`label-reconciler`**: Custom controller (5-minute resync period) that ensures CLO-managed labels stay consistent on cluster nodes.
* **`node-ip-controller`**: Custom controller managing public/external IP addresses on worker nodes via node annotations.

## Node Initialization & Labels

When a node joins with `--cloud-provider=external`, CCM sets:
* `spec.providerID`: `clo://<server-id>`
* Node addresses (`InternalIP`, `ExternalIP`) from CLO server network interfaces.
* Labels:
  * `hosting.provider.com/type`
  * `hosting.provider.com/project`
  * Standard Kubernetes region topology labels.
* Removes the `node.cloudprovider.kubernetes.io/uninitialized` taint once initialization succeeds.

## External IP Management (`clo.ru/external-ip`)

Worker nodes can request an automatically provisioned public IP address using the annotation:

```bash
kubectl annotate node <node-name> clo.ru/external-ip=true
```

* CCM assigns a free external IP in the CLO project or orders a new one and attaches it to the node.
* `node-ip-controller` tracks cleanup using the `clo.ru/external-ip-cleanup` finalizer; removing the annotation or deleting the node detaches and releases the IP (respecting CLO's 7-day deletion safety rule).
* **Strict Enforcement:** On worker nodes without `clo.ru/external-ip="true"`, CCM automatically detaches manually attached external IPs. Control-plane nodes (`node-role.kubernetes.io/control-plane` or `node-role.kubernetes.io/master`) are excluded from strict enforcement.

## LoadBalancer Management

For `Service` objects with `type: LoadBalancer`:
* CCM creates and reconciles a CLO LoadBalancer and stores its UUID in the `clo.ru/loadbalancer-id` annotation.
* Default TCP health monitor settings: `delay=80s`, `timeout=30s`, `maxRetries=3`.

## Foreign (Non-CLO) Nodes

* Nodes whose `spec.providerID` does not start with `clo://` are skipped by `InstanceExists` and other CLO-specific checks.
* To exclude non-CLO nodes from LoadBalancer backend pools, label them with:
  ```bash
  kubectl label node <node-name> node.kubernetes.io/exclude-from-external-load-balancers=true
  ```

## Configuration

CCM reads its cloud configuration from `/etc/kubernetes/cloud-config` (mounted from the `cloud-config` Secret in `kube-system`):

```yaml
apiToken: "<clo-api-token>"
apiUrl: "https://api.clo.ru"
httpTimeout: 120
projectID: "<clo-project-uuid>"
clusterID: "<cluster-id>"
```

## Building & Testing

```bash
# Run tests
go vet ./ccm/...
go test -race ./ccm/...

# Build binary
go build -o ccm-bin ./ccm/cmd/ccm

# Build and push container image
make -C build build-ccm
```
