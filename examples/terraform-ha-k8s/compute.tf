resource "tls_private_key" "k8s" {
  algorithm = "RSA"
  rsa_bits  = 4096
}

resource "local_sensitive_file" "ssh_key" {
  content         = tls_private_key.k8s.private_key_pem
  filename        = "${path.module}/id_rsa"
  file_permission = "0600"
}

data "clo_project_images" "all" {
  project_id = local.project_id
}

locals {
  ubuntu_images = [
    for img in data.clo_project_images.all.result : img.id
    if lower(img.os_distribution) == "ubuntu" && startswith(img.os_version, var.ubuntu_version)
  ]
  ubuntu_image_id = local.ubuntu_images[0]
}

resource "clo_compute_instance" "control_plane" {
  count = 3

  depends_on = [clo_network_vrouter.nat]

  project_id   = local.project_id
  name         = "${var.cluster_name}-cp-${count.index + 1}"
  flavor_vcpus = var.control_plane_vcpus
  flavor_ram   = var.control_plane_ram
  image_id     = local.ubuntu_image_id

  # user_data replaces the platform's generated cloud-init, so SSH keys must be
  # configured directly in #cloud-config instead of using keypairs.
  user_data = <<-EOT
    #cloud-config
    disable_root: false
    users:
      - name: root
        ssh_authorized_keys:
          - ${trimspace(tls_private_key.k8s.public_key_openssh)}
    runcmd:
      - |
        set -euo pipefail
        while fuser /var/lib/dpkg/lock-frontend >/dev/null 2>&1 || fuser /var/lib/apt/lists/lock >/dev/null 2>&1; do
          echo 'Waiting for apt lock...'
          sleep 5
        done
        if [ ! -f /recipe_success ]; then
          rm -f /recipe_fail /tmp/log.pipe
          wget -qO /root/bootstrap.sh '${var.bootstrap_script_url}'
          bash /root/bootstrap.sh --cloud-provider=external
        fi
        test -f /recipe_success
        if [ '${count.index}' -eq 0 ] && ! command -v helm >/dev/null 2>&1; then
          curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
        fi
  EOT

  block_device {
    bootable     = true
    storage_type = "volume"
    size         = var.control_plane_disk_gb
  }

  # Allocate a temporary/bastion external IP only on cp-1 for SSH provisioning.
  # cp-2 and cp-3 operate strictly on the internal network and are reached via cp-1.
  dynamic "addresses" {
    for_each = count.index == 0 ? [1] : []
    content {
      version         = 4
      external        = true
      ddos_protection = false
    }
  }
}

data "clo_compute_instance" "control_plane" {
  count = 3
  id    = clo_compute_instance.control_plane[count.index].id
}
