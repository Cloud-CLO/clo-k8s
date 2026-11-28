resource "random_id" "token_id" {
  byte_length = 3
}

resource "random_id" "token_secret" {
  byte_length = 8
}

resource "random_id" "certificate_key" {
  byte_length = 32
}

locals {
  bootstrap_token = "${random_id.token_id.hex}.${random_id.token_secret.hex}"
  certificate_key = random_id.certificate_key.hex

  helm_set_args = join(" ", [
    for k, v in var.extra_helm_set : "--set ${k}=${v}"
  ])

  kubeadm_init_yaml = yamlencode({
    apiVersion = "kubeadm.k8s.io/v1beta4"
    kind       = "InitConfiguration"
    bootstrapTokens = [{
      token = local.bootstrap_token
      ttl   = "24h0m0s"
    }]
    certificateKey = local.certificate_key
    localAPIEndpoint = {
      advertiseAddress = local.cp_internal_ips[0]
      bindPort         = 6443
    }
    nodeRegistration = {
      kubeletExtraArgs = [
        { name = "cloud-provider", value = "external" },
        { name = "node-ip", value = local.cp_internal_ips[0] },
      ]
    }
  })

  kubeadm_cluster_yaml = yamlencode({
    apiVersion           = "kubeadm.k8s.io/v1beta4"
    kind                 = "ClusterConfiguration"
    clusterName          = var.cluster_name
    controlPlaneEndpoint = "${local.lb_internal_ip}:6443"
    apiServer = {
      certSANs = concat(
        [local.lb_internal_ip, local.lb_external_ip],
        local.cp_internal_ips,
        [
          "127.0.0.1",
          "kubernetes",
          "kubernetes.default",
          "kubernetes.default.svc",
          "kubernetes.default.svc.cluster.local",
        ]
      )
    }
    controllerManager = {
      extraArgs = [
        { name = "cloud-provider", value = "external" },
      ]
    }
    networking = {
      serviceSubnet = var.service_subnet
      podSubnet     = var.pod_subnet
    }
  })

  kubelet_config_yaml = yamlencode({
    apiVersion   = "kubelet.config.k8s.io/v1beta1"
    kind         = "KubeletConfiguration"
    cgroupDriver = "systemd"
  })

  cloudprovider_values_yaml = yamlencode({
    global = {
      cloudConfig = {
        apiToken                    = var.clo_api_token
        apiUrl                      = var.clo_api_url
        clusterID                   = var.cluster_name
        projectID                   = local.project_id
        bootstrapUrl                = var.bootstrap_script_url
        autoscalerImageID           = ""
        autoscalerImageDistribution = "ubuntu"
        autoscalerImageVersion      = var.ubuntu_version
        controlPlaneEndpoint        = local.lb_internal_ip
      }
    }
    ccm = {
      args = {
        clusterName = var.cluster_name
        clusterCIDR = var.pod_subnet
      }
    }
    "cluster-autoscaler" = {
      autoDiscovery = {
        clusterName = var.cluster_name
      }
    }
  })
}

# Step 1: Prepare all 3 control-plane nodes using k8s-1.37.sh.
# Note: CLO instances can transition to ACTIVE before sshd/cloud-init finishes;
# connection timeout=15m retries SSH until sshd is up, and cloud-init status --wait
# ensures cloud-init/apt locks are settled before running the bootstrap script.
resource "terraform_data" "prepare_nodes" {
  count = 3

  depends_on = [
    local_sensitive_file.ssh_key,
    clo_compute_instance.control_plane,
    clo_network_vrouter.nat,
  ]

  connection {
    type         = "ssh"
    user         = "root"
    private_key  = clo_compute_keypair.k8s.private_key
    host         = count.index == 0 ? local.cp1_external_ip : local.cp_internal_ips[count.index]
    bastion_host = count.index == 0 ? null : local.cp1_external_ip
    bastion_user = count.index == 0 ? null : "root"
    timeout      = "15m"
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      "cloud-init status --wait || true",
      "while fuser /var/lib/dpkg/lock-frontend >/dev/null 2>&1 || fuser /var/lib/apt/lists/lock >/dev/null 2>&1; do echo 'Waiting for apt lock...'; sleep 5; done",
      "if [ ! -f /recipe_success ]; then rm -f /recipe_fail /tmp/log.pipe && wget -qO /root/bootstrap.sh '${var.bootstrap_script_url}' && bash /root/bootstrap.sh --cloud-provider=external; fi",
      "test -f /recipe_success",
      "if [ '${count.index}' -eq 0 ] && ! command -v helm >/dev/null 2>&1; then curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash; fi",
    ]
  }
}

# Step 2: Initialize the first control-plane node (cp-1).
resource "terraform_data" "init_cp_1" {
  depends_on = [
    terraform_data.prepare_nodes,
    clo_network_loadbalancer_rule.k8s_api,
  ]

  connection {
    type        = "ssh"
    user        = "root"
    private_key = clo_compute_keypair.k8s.private_key
    host        = local.cp1_external_ip
    timeout     = "10m"
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      "cat <<'EOF' > /root/kubeadm-init.yaml\n${local.kubeadm_init_yaml}---\n${local.kubeadm_cluster_yaml}---\n${local.kubelet_config_yaml}EOF",
      "if [ ! -f /etc/kubernetes/admin.conf ]; then kubeadm init --config=/root/kubeadm-init.yaml --upload-certs; fi",
      # Point root's local kubeconfig on cp-1 to cp-1's internal IP to avoid LBaaS hairpinning.
      "mkdir -p /root/.kube && sed 's|https://${local.lb_internal_ip}:6443|https://${local.cp_internal_ips[0]}:6443|g' /etc/kubernetes/admin.conf > /root/.kube/config",
      "kubectl label --overwrite ns kube-system pod-security.kubernetes.io/enforce=privileged",
    ]
  }
}

# Step 3: Sequentially join cp-2 and cp-3 to form an HA etcd/control-plane quorum.
resource "terraform_data" "join_cp_2" {
  depends_on = [terraform_data.init_cp_1]

  connection {
    type         = "ssh"
    user         = "root"
    private_key  = clo_compute_keypair.k8s.private_key
    host         = local.cp_internal_ips[1]
    bastion_host = local.cp1_external_ip
    bastion_user = "root"
    timeout      = "10m"
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      "echo 'Waiting for internal LBaaS endpoint ${local.lb_internal_ip}:6443 from cp-2...'",
      "lb_ready=false; for i in $(seq 1 60); do if curl -sk --max-time 5 https://${local.lb_internal_ip}:6443/readyz | grep -q ok; then lb_ready=true; break; fi; sleep 5; done; [ \"$lb_ready\" = \"true\" ]",
      <<-EOT
      cat <<'EOF' > /root/kubeadm-join.yaml
      apiVersion: kubeadm.k8s.io/v1beta4
      kind: JoinConfiguration
      discovery:
        bootstrapToken:
          apiServerEndpoint: "${local.lb_internal_ip}:6443"
          token: "${local.bootstrap_token}"
          unsafeSkipCAVerification: true
      controlPlane:
        localAPIEndpoint:
          advertiseAddress: "${local.cp_internal_ips[1]}"
          bindPort: 6443
        certificateKey: "${local.certificate_key}"
      nodeRegistration:
        kubeletExtraArgs:
          - name: cloud-provider
            value: external
          - name: node-ip
            value: "${local.cp_internal_ips[1]}"
      EOF
      EOT
      ,
      "if [ ! -f /etc/kubernetes/kubelet.conf ]; then kubeadm join --config=/root/kubeadm-join.yaml; fi",
    ]
  }
}

resource "terraform_data" "join_cp_3" {
  depends_on = [terraform_data.join_cp_2]

  connection {
    type         = "ssh"
    user         = "root"
    private_key  = clo_compute_keypair.k8s.private_key
    host         = local.cp_internal_ips[2]
    bastion_host = local.cp1_external_ip
    bastion_user = "root"
    timeout      = "10m"
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      <<-EOT
      cat <<'EOF' > /root/kubeadm-join.yaml
      apiVersion: kubeadm.k8s.io/v1beta4
      kind: JoinConfiguration
      discovery:
        bootstrapToken:
          apiServerEndpoint: "${local.lb_internal_ip}:6443"
          token: "${local.bootstrap_token}"
          unsafeSkipCAVerification: true
      controlPlane:
        localAPIEndpoint:
          advertiseAddress: "${local.cp_internal_ips[2]}"
          bindPort: 6443
        certificateKey: "${local.certificate_key}"
      nodeRegistration:
        kubeletExtraArgs:
          - name: cloud-provider
            value: external
          - name: node-ip
            value: "${local.cp_internal_ips[2]}"
      EOF
      EOT
      ,
      "if [ ! -f /etc/kubernetes/kubelet.conf ]; then kubeadm join --config=/root/kubeadm-join.yaml; fi",
    ]
  }
}

# Step 4: Install Kilo CNI and the unified cloudprovider Helm chart (CCM, CSI, CA, Cluster Autoscaler).
resource "terraform_data" "install_cni_and_chart" {
  depends_on = [terraform_data.join_cp_3]

  triggers_replace = [
    var.chart_oci_url,
    var.chart_version,
    var.local_chart_path,
    sha256(local.cloudprovider_values_yaml),
    jsonencode(var.extra_helm_set),
    filebase64sha256("${path.module}/manifests/kilo.yaml"),
  ]

  connection {
    type        = "ssh"
    user        = "root"
    private_key = clo_compute_keypair.k8s.private_key
    host        = local.cp1_external_ip
    timeout     = "10m"
  }

  provisioner "file" {
    source      = "${path.module}/manifests/kilo.yaml"
    destination = "/root/kilo.yaml"
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      "kubectl apply -f /root/kilo.yaml",
      "kubectl -n kube-system rollout status ds/kilo --timeout=300s",
      "cat <<'EOF' > /root/cloudprovider-values.yaml\n${local.cloudprovider_values_yaml}EOF",
      var.local_chart_path != "" ? "echo 'Installing from local chart path is handled via local-exec scp'" : "helm upgrade --install clo '${var.chart_oci_url}' --version '${var.chart_version}' -n kube-system -f /root/cloudprovider-values.yaml ${local.helm_set_args}",
    ]
  }

  provisioner "local-exec" {
    command = var.local_chart_path == "" ? "true" : <<-EOT
      set -euo pipefail
      scp -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i "${local_sensitive_file.ssh_key.filename}" -r "${var.local_chart_path}" "root@${local.cp1_external_ip}:/root/cloudprovider-chart"
      ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i "${local_sensitive_file.ssh_key.filename}" "root@${local.cp1_external_ip}" \
        "helm dependency build /root/cloudprovider-chart && helm upgrade --install clo /root/cloudprovider-chart -n kube-system -f /root/cloudprovider-values.yaml ${local.helm_set_args}"
    EOT
  }

  provisioner "remote-exec" {
    inline = [
      "set -euo pipefail",
      "kubectl -n kube-system rollout status deploy/clo-ccm --timeout=300s",
      "kubectl -n kube-system rollout status deploy/clo-csi-controller --timeout=300s",
      "kubectl -n kube-system rollout status deploy/clo-ca --timeout=300s",
    ]
  }
}

# Step 5: Fetch kubeconfig locally and rewrite server endpoint to external LBaaS IP.
resource "terraform_data" "fetch_kubeconfig" {
  depends_on = [terraform_data.install_cni_and_chart]

  provisioner "local-exec" {
    command = <<-EOT
      set -euo pipefail
      ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i "${local_sensitive_file.ssh_key.filename}" "root@${local.cp1_external_ip}" \
        "cat /etc/kubernetes/admin.conf" | sed "s|https://${local.lb_internal_ip}:6443|https://${local.lb_external_ip}:6443|g" > "${path.module}/kubeconfig"
      chmod 600 "${path.module}/kubeconfig"
    EOT
  }
}

# Step 6: Detach the temporary bastion external IP from cp-1 so only the Load Balancer remains public.
resource "terraform_data" "detach_cp1_external_ip" {
  depends_on = [terraform_data.fetch_kubeconfig]

  provisioner "local-exec" {
    command = <<-EOT
      set -euo pipefail
      if [ -z "${local.cp1_external_address_id}" ]; then
        exit 0
      fi
      curl -sfS -X POST \
        -H "Authorization: Bearer ${var.clo_api_token}" \
        "${var.clo_api_url}/v2/addresses/${local.cp1_external_address_id}/detach" >/dev/null
      # Best-effort delete (CLO prevents deleting IPs younger than 7 days with HTTP 422).
      curl -sS -X DELETE \
        -H "Authorization: Bearer ${var.clo_api_token}" \
        "${var.clo_api_url}/v2/addresses/${local.cp1_external_address_id}" >/dev/null || true
    EOT
  }
}
