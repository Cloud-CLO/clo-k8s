output "project_id" {
  description = "UUID of the created CLO project"
  value       = local.project_id
}

output "vrouter_id" {
  description = "UUID of the project NAT virtual router"
  value       = clo_network_vrouter.nat.id
}

output "lb_internal_ip" {
  description = "Internal LBaaS IP used by Kubernetes nodes and Cluster Autoscaler"
  value       = local.lb_internal_ip
}

output "lb_external_ip" {
  description = "External LBaaS IP used for kubeconfig access"
  value       = local.lb_external_ip
}

output "control_plane_internal_ips" {
  description = "Internal IPs of the 3 control-plane nodes"
  value       = local.cp_internal_ips
}

output "cp1_bastion_ip" {
  description = "Temporary external IP of cp-1 used during bootstrap (detached after cluster creation)"
  value       = local.cp1_external_ip
}

output "kubeconfig_path" {
  description = "Path to the generated kubeconfig file"
  value       = "${path.module}/kubeconfig"
}

output "ssh_key_path" {
  description = "Path to the generated SSH private key"
  value       = local_sensitive_file.ssh_key.filename
}
