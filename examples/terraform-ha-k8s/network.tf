data "terracurl_request" "project_networks" {
  name   = "clo-project-networks"
  url    = "${var.clo_api_url}/v2/projects/${local.project_id}/networks"
  method = "GET"

  headers = {
    Authorization = "Bearer ${var.clo_api_token}"
  }

  response_codes = [200]
}

resource "clo_network_vrouter" "nat" {
  project_id = local.project_id
  name       = "${var.cluster_name}-router"
  enabled    = true
  private_networks = [
    for net in jsondecode(data.terracurl_request.project_networks.response).result : net.id
    if net.is_private
  ]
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

resource "clo_network_ip" "lb_external" {
  project_id      = local.project_id
  ddos_protection = false
}

resource "clo_network_ip_attach" "lb_external" {
  address_id  = clo_network_ip.lb_external.id
  entity_name = "loadbalancer"
  entity_id   = clo_network_loadbalancer.k8s_api.id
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

  # Internal (RFC1918) address IDs and IPs for each control-plane node
  cp_internal_address_ids = [
    for inst in data.clo_compute_instance.control_plane : [
      for addr_id in inst.addresses : addr_id
      if can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[0-1])\\.|192\\.168\\.)", local.ip_by_id[addr_id].address))
    ][0]
  ]

  cp_internal_ips = [
    for addr_id in local.cp_internal_address_ids : local.ip_by_id[addr_id].address
  ]

  # External (public) address ID and IP of cp-1 used temporarily as SSH bastion during bootstrap
  cp1_external_address_ids = [
    for addr_id in data.clo_compute_instance.control_plane[0].addresses : addr_id
    if !can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[0-1])\\.|192\\.168\\.)", local.ip_by_id[addr_id].address))
  ]
  cp1_external_address_id = try(local.cp1_external_address_ids[0], "")
  cp1_external_ip         = try(local.ip_by_id[local.cp1_external_address_id].address, "")

  # Internal (RFC1918) and External (public) IPs of the control-plane Load Balancer
  lb_internal_ip = [
    for addr_id in clo_network_loadbalancer.k8s_api.addresses : local.ip_by_id[addr_id].address
    if can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[0-1])\\.|192\\.168\\.)", local.ip_by_id[addr_id].address))
  ][0]

  lb_external_ip = clo_network_ip.lb_external.address
}

resource "clo_network_loadbalancer_rule" "k8s_api" {
  count = 3

  loadbalancer_id        = clo_network_loadbalancer.k8s_api.id
  address_id             = local.cp_internal_address_ids[count.index]
  external_protocol_port = 6443
  internal_protocol_port = 6443

  depends_on = [clo_network_ip_attach.lb_external]
}
