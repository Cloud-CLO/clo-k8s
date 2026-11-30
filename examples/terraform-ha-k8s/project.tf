resource "clo_project" "k8s" {
  display_name  = var.project_name
  description   = "Kubernetes HA cluster (${var.cluster_name}) managed by Terraform"
  force_destroy = true
}

locals {
  project_id = clo_project.k8s.id
}
