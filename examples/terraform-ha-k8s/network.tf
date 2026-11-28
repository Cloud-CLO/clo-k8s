resource "clo_network_vrouter" "nat" {
  project_id = local.project_id
  name       = "${var.cluster_name}-router"
  enabled    = true
}

resource "clo_network_loadbalancer" "k8s_api" {
  project_id          = local.project_id
  name                = "${var.cluster_name}-api-lb"
  algorithm           = "ROUND_ROBIN"
  session_persistence = false

  healthmonitor {
    type        = "TCP"
    delay       = 80
    timeout     = 15
    max_retries = 3
  }
}

data "clo_network_ips" "project" {
  project_id = local.project_id

  depends_on = [
    clo_compute_instance.control_plane,
    clo_network_loadbalancer.k8s_api,
  ]
}

locals {
  ip_by_id = {
    for ip in data.clo_network_ips.project.result : ip.id => ip
  }

  # Internal (FIXED) address IDs and IPs for each control-plane node
  cp_internal_address_ids = [
    for inst in data.clo_compute_instance.control_plane : [
      for addr_id in inst.addresses : addr_id
      if local.ip_by_id[addr_id].type == "FIXED"
    ][0]
  ]

  cp_internal_ips = [
    for addr_id in local.cp_internal_address_ids : local.ip_by_id[addr_id].address
  ]

  # External (FLOATING) IP of cp-1 used as SSH bastion
  cp1_external_ip = [
    for addr_id in data.clo_compute_instance.control_plane[0].addresses : local.ip_by_id[addr_id].address
    if local.ip_by_id[addr_id].type == "FLOATING"
  ][0]

  # Internal (FIXED) and External (FLOATING) IPs of the control-plane Load Balancer
  lb_internal_ip = [
    for addr_id in clo_network_loadbalancer.k8s_api.addresses : local.ip_by_id[addr_id].address
    if local.ip_by_id[addr_id].type == "FIXED"
  ][0]

  lb_external_ip = [
    for addr_id in clo_network_loadbalancer.k8s_api.addresses : local.ip_by_id[addr_id].address
    if local.ip_by_id[addr_id].type == "FLOATING"
  ][0]
}

resource "clo_network_loadbalancer_rule" "k8s_api" {
  count = 3

  loadbalancer_id        = clo_network_loadbalancer.k8s_api.id
  address_id             = local.cp_internal_address_ids[count.index]
  external_protocol_port = 6443
  internal_protocol_port = 6443
}
