variable "clo_api_token" {
  description = "CLO API bearer token"
  type        = string
  sensitive   = true
}

variable "clo_api_url" {
  description = "CLO API base URL"
  type        = string
  default     = "https://api.clo.ru"
}

variable "project_name" {
  description = "Display name of the CLO project to create"
  type        = string
  default     = "k8s-project"
}

variable "cluster_name" {
  description = "Kubernetes cluster name"
  type        = string
  default     = "clo-k8s"
}

variable "control_plane_vcpus" {
  description = "Number of vCPUs per control-plane node"
  type        = number
  default     = 4
}

variable "control_plane_ram" {
  description = "RAM (GB) per control-plane node"
  type        = number
  default     = 4
}

variable "control_plane_disk_gb" {
  description = "Boot volume size (GB) per control-plane node"
  type        = number
  default     = 40
}

variable "ubuntu_version" {
  description = "Ubuntu OS version prefix to select from project images"
  type        = string
  default     = "26"
}

variable "bootstrap_script_url" {
  description = "URL of the node bootstrap script"
  type        = string
  default     = "http://rep.clo.ru/recipe/k8s-1.37.sh"
}

variable "pod_subnet" {
  description = "Kubernetes Pod CIDR"
  type        = string
  default     = "10.42.0.0/16"
}

variable "service_subnet" {
  description = "Kubernetes Service CIDR"
  type        = string
  default     = "10.43.0.0/16"
}

variable "chart_oci_url" {
  description = "OCI URL of the cloudprovider Helm chart"
  type        = string
  default     = "oci://ghcr.io/cloud-clo/clo-k8s/charts/cloudprovider"
}

variable "chart_version" {
  description = "Helm chart version to install (e.g. 1.0.1 or 0.0.0-dev.<sha>)"
  type        = string
  default     = "1.0.1"
}

variable "local_chart_path" {
  description = "Optional local path to helm-charts/cloudprovider for development (overrides chart_oci_url when set)"
  type        = string
  default     = ""
}

variable "extra_helm_set" {
  description = "Additional --set key=value overrides passed to helm upgrade --install"
  type        = map(string)
  default     = {}
}
