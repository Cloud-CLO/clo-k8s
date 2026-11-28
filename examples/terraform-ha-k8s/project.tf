resource "terracurl_request" "project" {
  name   = "clo-project-${var.project_name}"
  url    = "${var.clo_api_url}/v2/projects"
  method = "POST"

  headers = {
    Authorization = "Bearer ${var.clo_api_token}"
    Content-Type  = "application/json"
  }

  request_body = jsonencode({
    display_name = var.project_name
    description  = "Kubernetes HA cluster (${var.cluster_name}) managed by Terraform"
  })

  response_codes = [200, 201]

  destroy_url    = "${var.clo_api_url}/v2/projects/{response.result.id}"
  destroy_method = "DELETE"

  destroy_headers = {
    Authorization = "Bearer ${var.clo_api_token}"
  }

  destroy_response_codes = [200, 202, 204, 404]
}

locals {
  project_id = jsondecode(terracurl_request.project.response).result.id
}
