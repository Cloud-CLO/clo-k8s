terraform {
  required_version = ">= 1.6.0"

  required_providers {
    clo = {
      source  = "clo-ru/clo"
      version = "~> 2.11.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.6"
    }
    local = {
      source  = "hashicorp/local"
      version = "~> 2.5"
    }
    tls = {
      source  = "hashicorp/tls"
      version = "~> 4.0"
    }
  }
}

provider "clo" {
  auth_url = var.clo_api_url
  token    = var.clo_api_token
}
