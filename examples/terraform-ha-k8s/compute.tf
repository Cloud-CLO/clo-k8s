resource "clo_compute_keypair" "k8s" {
  project_id = local.project_id
  name       = "${var.cluster_name}-key"
}

resource "local_sensitive_file" "ssh_key" {
  content         = clo_compute_keypair.k8s.private_key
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

  project_id   = local.project_id
  name         = "${var.cluster_name}-cp-${count.index + 1}"
  flavor_vcpus = var.control_plane_vcpus
  flavor_ram   = var.control_plane_ram
  image_id     = local.ubuntu_image_id
  keypairs     = [clo_compute_keypair.k8s.id]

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
