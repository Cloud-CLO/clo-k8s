# HA Kubernetes 1.37 Cluster on CLO (Terraform)

Ready-to-use Terraform example for provisioning an HA Kubernetes 1.37 cluster with 3 control-plane nodes in a new isolated CLO project (`k8s-project`), including a LoadBalancer (LBaaS), **Kilo** CNI (WireGuard mesh, `--encapsulate=always`), and the unified **cloudprovider** Helm chart (`clo-ccm`, `clo-csi`, `clo-ca` + `cluster-autoscaler`).

## Provisioned Resources

1. A new CLO project `k8s-project` (`clo_project`) and a virtual router (`clo_network_vrouter`) for outbound NAT internet access from the private network.
2. A locally generated SSH keypair (`tls_private_key`) injected via `cloud-init` (`user_data`), and 3 control-plane nodes (`Ubuntu 26`, `4 vCPU / 4 GB RAM / 40 GB`). Only `cp-1` receives a public IP (SSH bastion); cluster traffic stays on the private network.
3. A LoadBalancer (`clo_network_loadbalancer`) with 3 TCP forwarding rules (`6443 -> 6443`):
   * Nodes, `cluster-autoscaler`, and `kubeadm` connect to the **internal LBaaS IP**;
   * Local `kubeconfig` is configured with the **external LBaaS IP**.
4. Node preparation via `user_data` (`http://rep.clo.ru/recipe/k8s-1.37.sh --cloud-provider=external`), HA `kubeadm` initialization, Kilo CNI installation, and deployment of the `oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider` Helm chart.

## Quick Start

```bash
export TF_VAR_clo_api_token="<your-clo-api-token>"
terraform init
terraform apply
```

Once complete:

```bash
export KUBECONFIG=./kubeconfig
kubectl get nodes -o wide
kubectl -n kube-system get pods
```

## Using Dev Builds During Development

Every push to `main` publishes dev container images and a dev OCI Helm chart (`0.0.0-dev.<short_sha>`):

```bash
terraform apply \
  -var="chart_version=0.0.0-dev.a1b2c3d"
```

To test local Helm chart changes without publishing to OCI:

```bash
terraform apply \
  -var="local_chart_path=../../helm-charts/cloudprovider" \
  -var='extra_helm_set={"ccm.image.tag":"dev-a1b2c3d","ca.image.tag":"dev-a1b2c3d","csi.image.tag":"dev-a1b2c3d"}'
```

## Cleanup

```bash
terraform destroy
```

`terraform destroy` removes the compute instances, load balancer, SSH keypair, and the `k8s-project` project.

## Automated End-to-End Test

You can run the full automated e2e test suite (Terraform HA bootstrap, CSI volume provisioning, Cluster Autoscaler scale-up, CCM node initialization, `clo.ru/external-ip`, and `Service` `type: LoadBalancer`) from the repository root:

```bash
CLO_API_TOKEN="<your-token>" ./scripts/e2e-test.sh
```

Use `--skip-deploy` to run tests against an already provisioned cluster (`KUBECONFIG`), or `--keep-cluster` to preserve the environment after completion. Run `./scripts/e2e-test.sh --help` for all options.
