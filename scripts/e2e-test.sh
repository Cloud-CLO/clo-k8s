#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
TF_DIR="${REPO_ROOT}/examples/terraform-ha-k8s"

NAMESPACE="clo-e2e-test"
SKIP_DEPLOY=false
KEEP_CLUSTER=false
DESTROY_ON_FAIL=false
SKIP_LB=false
SKIP_EXTERNAL_IP=false
CHART_VERSION=""
PROJECT_NAME="k8s-e2e-$(date -u +%Y%m%d-%H%M%S)"
KUBECONFIG_ARG=""
CLO_API_URL="${CLO_API_URL:-https://api.clo.ru}"

usage() {
  cat <<'EOF'
Usage: scripts/e2e-test.sh [options]

End-to-end test suite for clo-k8s (Terraform HA bootstrap, CSI, CA, and CCM).

Options:
  --skip-deploy           Skip Terraform apply and use an existing cluster via KUBECONFIG
  --kubeconfig <path>     Path to kubeconfig (overrides KUBECONFIG for --skip-deploy)
  --keep-cluster          Do not destroy the test cluster/project after tests succeed
  --destroy-on-fail       Destroy the Terraform-created project even if a test fails
  --chart-version <ver>   Override Helm chart_version passed to Terraform
  --project-name <name>   Override CLO project_name (default: k8s-e2e-<timestamp>)
  --skip-lb               Skip CCM Service type=LoadBalancer test
  --skip-external-ip      Skip CCM node annotation clo.ru/external-ip test
  -h, --help              Show this help message

Environment variables:
  CLO_API_TOKEN           CLO.ru API token (or TF_VAR_clo_api_token); required unless --skip-deploy
  KUBECONFIG              Path to kubeconfig when using --skip-deploy
                          (defaults to examples/terraform-ha-k8s/kubeconfig)
  CLO_API_URL             CLO.ru API base URL (default: https://api.clo.ru)
EOF
}

log() {
  printf '[%s] %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$*"
}

fail() {
  printf '[%s] ERROR: %s\n' "$(date -u '+%H:%M:%S')" "$*" >&2
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --skip-deploy)
      SKIP_DEPLOY=true
      shift
      ;;
    --kubeconfig)
      [[ $# -ge 2 ]] || fail "--kubeconfig requires a value"
      KUBECONFIG_ARG="$2"
      shift 2
      ;;
    --keep-cluster)
      KEEP_CLUSTER=true
      shift
      ;;
    --destroy-on-fail)
      DESTROY_ON_FAIL=true
      shift
      ;;
    --chart-version)
      [[ $# -ge 2 ]] || fail "--chart-version requires a value"
      CHART_VERSION="$2"
      shift 2
      ;;
    --project-name)
      [[ $# -ge 2 ]] || fail "--project-name requires a value"
      PROJECT_NAME="$2"
      shift 2
      ;;
    --skip-lb)
      SKIP_LB=true
      shift
      ;;
    --skip-external-ip)
      SKIP_EXTERNAL_IP=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      fail "Unknown option: $1"
      ;;
  esac
done

CLO_API_TOKEN="${CLO_API_TOKEN:-${TF_VAR_clo_api_token:-}}"
if [[ "$SKIP_DEPLOY" == false && -z "$CLO_API_TOKEN" ]]; then
  fail "CLO_API_TOKEN (or TF_VAR_clo_api_token) must be set unless --skip-deploy is used"
fi

for cmd in kubectl curl; do
  command -v "$cmd" >/dev/null 2>&1 || fail "Required command not found: $cmd"
done
if [[ "$SKIP_DEPLOY" == false ]]; then
  command -v terraform >/dev/null 2>&1 || fail "Required command not found: terraform"
fi

CREATED_CLUSTER=false
PROJECT_ID=""

cleanup_namespace() {
  if [[ -n "${KUBECONFIG:-}" && -f "${KUBECONFIG}" ]]; then
    if kubectl get namespace "${NAMESPACE}" >/dev/null 2>&1; then
      log "Deleting test namespace ${NAMESPACE}..."
      kubectl delete namespace "${NAMESPACE}" --wait=true --timeout=180s || true
    fi
  fi
}

cleanup_project() {
  if [[ -z "${PROJECT_ID}" || -z "${CLO_API_TOKEN}" ]]; then
    return 0
  fi

  log "Deleting test CLO project ${PROJECT_ID} via API..."
  local http_code
  http_code="$(curl -sS -o /dev/null -w '%{http_code}' -X DELETE \
    -H "Authorization: Bearer ${CLO_API_TOKEN}" \
    "${CLO_API_URL}/v2/projects/${PROJECT_ID}")"
  if [[ "$http_code" != "200" && "$http_code" != "202" && "$http_code" != "204" && "$http_code" != "404" ]]; then
    log "Warning: unexpected HTTP ${http_code} while deleting project ${PROJECT_ID}"
  else
    log "Project ${PROJECT_ID} deletion requested (HTTP ${http_code}), waiting for DELETED/404..."
    for _ in $(seq 1 36); do
      local status_resp status_code
      status_resp="$(curl -sS -w '\n%{http_code}' -H "Authorization: Bearer ${CLO_API_TOKEN}" \
        "${CLO_API_URL}/v2/projects/${PROJECT_ID}/detail" 2>/dev/null || true)"
      status_code="${status_resp##*$'\n'}"
      if [[ "$status_code" == "404" ]] || echo "$status_resp" | grep -q '"status":"DELETED"'; then
        log "Project ${PROJECT_ID} is removed (status_code=${status_code})."
        break
      fi
      sleep 5
    done
  fi

  local resources
  resources="$(terraform -chdir="${TF_DIR}" state list 2>/dev/null || true)"
  if [[ -n "$resources" ]]; then
    log "Cleaning Terraform state..."
    while IFS= read -r res; do
      [[ -n "$res" ]] && terraform -chdir="${TF_DIR}" state rm "$res" >/dev/null
    done <<< "$resources"
  fi
}

on_exit() {
  local exit_code=$?
  set +e
  if [[ $exit_code -eq 0 ]]; then
    cleanup_namespace
    if [[ "$CREATED_CLUSTER" == true && "$KEEP_CLUSTER" == false ]]; then
      cleanup_project
    fi
  else
    log "Test run failed with exit code ${exit_code}."
    if [[ "$CREATED_CLUSTER" == true && "$DESTROY_ON_FAIL" == true ]]; then
      cleanup_namespace
      cleanup_project
    elif [[ "$CREATED_CLUSTER" == true ]]; then
      log "Cluster preserved for debugging (PROJECT_ID=${PROJECT_ID}, KUBECONFIG=${KUBECONFIG:-})."
    fi
  fi
  exit "$exit_code"
}
trap on_exit EXIT

# ---------------------------------------------------------------------------
# 1. Deploy cluster via Terraform (unless --skip-deploy)
# ---------------------------------------------------------------------------
if [[ "$SKIP_DEPLOY" == false ]]; then
  log "Initializing Terraform in ${TF_DIR}..."
  terraform -chdir="${TF_DIR}" init -input=false

  tf_args=(-auto-approve -input=false "-var=project_name=${PROJECT_NAME}")
  if [[ -n "$CHART_VERSION" ]]; then
    tf_args+=("-var=chart_version=${CHART_VERSION}")
  fi

  log "Applying Terraform configuration..."
  TF_VAR_clo_api_token="${CLO_API_TOKEN}" terraform -chdir="${TF_DIR}" apply "${tf_args[@]}"
  CREATED_CLUSTER=true
  PROJECT_ID="$(terraform -chdir="${TF_DIR}" output -raw project_id)"
  export KUBECONFIG="${TF_DIR}/kubeconfig"
  log "Cluster deployed (project_id=${PROJECT_ID}, kubeconfig=${KUBECONFIG})."
else
  if [[ -n "$KUBECONFIG_ARG" ]]; then
    export KUBECONFIG="$KUBECONFIG_ARG"
  elif [[ -f "${TF_DIR}/kubeconfig" ]]; then
    export KUBECONFIG="${TF_DIR}/kubeconfig"
  elif [[ -z "${KUBECONFIG:-}" ]]; then
    fail "No kubeconfig found; pass --kubeconfig <path> or set KUBECONFIG"
  fi
  kubectl cluster-info >/dev/null 2>&1 || fail "Cannot reach cluster using KUBECONFIG=${KUBECONFIG}"
  log "Using existing cluster via KUBECONFIG=${KUBECONFIG}."
fi

# ---------------------------------------------------------------------------
# 2. Verify control-plane nodes, CCM initialization, and kube-system pods
# ---------------------------------------------------------------------------
log "Verifying nodes and kube-system components..."
kubectl get nodes -o wide

for deploy in clo-ccm clo-csi-controller clo-ca clo-externalgrpc-cluster-autoscaler; do
  kubectl rollout status "deployment/${deploy}" -n kube-system --timeout=180s
done
kubectl rollout status daemonset/clo-csi-node -n kube-system --timeout=180s

verify_ccm_node() {
  local node="$1"
  local provider_id type_label project_label uninit_taint

  provider_id="$(kubectl get node "$node" -o jsonpath='{.spec.providerID}')"
  [[ "$provider_id" == clo://* ]] || fail "Node ${node} missing clo:// providerID (got: '${provider_id}')"

  type_label="$(kubectl get node "$node" -o jsonpath='{.metadata.labels.hosting\.provider\.com/type}')"
  [[ -n "$type_label" ]] || fail "Node ${node} missing label hosting.provider.com/type"

  project_label="$(kubectl get node "$node" -o jsonpath='{.metadata.labels.hosting\.provider\.com/project}')"
  [[ -n "$project_label" ]] || fail "Node ${node} missing label hosting.provider.com/project"

  uninit_taint="$(kubectl get node "$node" -o jsonpath='{.spec.taints[?(@.key=="node.cloudprovider.kubernetes.io/uninitialized")].key}')"
  [[ -z "$uninit_taint" ]] || fail "Node ${node} still has uninitialized taint"

  log "CCM node check passed for ${node} (providerID=${provider_id}, type=${type_label}, project=${project_label})."
}

mapfile -t CP_NODES < <(kubectl get nodes -l node-role.kubernetes.io/control-plane -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}')
[[ ${#CP_NODES[@]} -gt 0 ]] || fail "No control-plane nodes found"
for node in "${CP_NODES[@]}"; do
  kubectl wait --for=condition=Ready "node/${node}" --timeout=120s
  verify_ccm_node "$node"
done

# ---------------------------------------------------------------------------
# 3. Test CSI + Cluster Autoscaler (PVC + Pod -> Worker scale-up)
# ---------------------------------------------------------------------------
log "Creating test namespace ${NAMESPACE}, 5Gi PVC, and Pod..."
kubectl create namespace "${NAMESPACE}" --dry-run=client -o yaml | kubectl apply --validate=false -f -

cat <<EOF | kubectl apply --validate=false -f -
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: e2e-pvc
  namespace: ${NAMESPACE}
spec:
  accessModes:
    - ReadWriteOnce
  storageClassName: clo-storage
  resources:
    requests:
      storage: 5Gi
---
apiVersion: v1
kind: Pod
metadata:
  name: e2e-app
  namespace: ${NAMESPACE}
  labels:
    app: e2e-app
spec:
  containers:
    - name: nginx
      image: nginx:1.27-alpine
      ports:
        - containerPort: 80
      command:
        - sh
        - -c
        - "echo clo-e2e-ok > /usr/share/nginx/html/index.html && exec nginx -g 'daemon off;'"
      volumeMounts:
        - name: data
          mountPath: /usr/share/nginx/html
      readinessProbe:
        httpGet:
          path: /
          port: 80
        initialDelaySeconds: 2
        periodSeconds: 5
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: e2e-pvc
EOF

log "Waiting for e2e-pvc to become Bound (timeout 180s)..."
for _ in $(seq 1 36); do
  pvc_phase="$(kubectl get pvc e2e-pvc -n "${NAMESPACE}" -o jsonpath='{.status.phase}')"
  if [[ "$pvc_phase" == "Bound" ]]; then
    break
  fi
  sleep 5
done
[[ "$(kubectl get pvc e2e-pvc -n "${NAMESPACE}" -o jsonpath='{.status.phase}')" == "Bound" ]] || fail "PVC e2e-pvc did not reach Bound"
log "PVC e2e-pvc is Bound."

log "Waiting for Pod e2e-app to become Ready (includes CA worker provisioning & CSI attach/mount, timeout 900s)..."
kubectl wait --for=condition=Ready pod/e2e-app -n "${NAMESPACE}" --timeout=900s

POD_NODE="$(kubectl get pod e2e-app -n "${NAMESPACE}" -o jsonpath='{.spec.nodeName}')"
POD_CONTENT="$(kubectl exec -n "${NAMESPACE}" e2e-app -- cat /usr/share/nginx/html/index.html | tr -d '\r\n')"
[[ "$POD_CONTENT" == "clo-e2e-ok" ]] || fail "Unexpected volume content: '${POD_CONTENT}'"
log "Pod e2e-app is Running on node ${POD_NODE} and volume read/write succeeded (${POD_CONTENT})."

WORKER_NODE="$(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' -o jsonpath='{.items[0].metadata.name}')"
[[ -n "$WORKER_NODE" ]] || fail "Expected at least one worker node"
verify_ccm_node "$WORKER_NODE"

# ---------------------------------------------------------------------------
# 4. Test CCM External IP management on worker node (clo.ru/external-ip)
# ---------------------------------------------------------------------------
if [[ "$SKIP_EXTERNAL_IP" == false ]]; then
  log "Testing CCM clo.ru/external-ip=true on worker node ${WORKER_NODE}..."
  kubectl annotate node "${WORKER_NODE}" clo.ru/external-ip=true --overwrite

  worker_ext_ip=""
  for _ in $(seq 1 72); do
    worker_ext_ip="$(kubectl get node "${WORKER_NODE}" -o jsonpath='{.status.addresses[?(@.type=="ExternalIP")].address}')"
    if [[ -n "$worker_ext_ip" ]]; then
      break
    fi
    sleep 5
  done
  [[ -n "$worker_ext_ip" ]] || fail "Worker node ${WORKER_NODE} did not receive ExternalIP"
  log "Worker node ${WORKER_NODE} received ExternalIP: ${worker_ext_ip}."

  log "Removing clo.ru/external-ip annotation from ${WORKER_NODE} and verifying cleanup..."
  kubectl annotate node "${WORKER_NODE}" clo.ru/external-ip-

  for _ in $(seq 1 72); do
    worker_ext_ip="$(kubectl get node "${WORKER_NODE}" -o jsonpath='{.status.addresses[?(@.type=="ExternalIP")].address}')"
    if [[ -z "$worker_ext_ip" ]]; then
      break
    fi
    sleep 5
  done
  [[ -z "$worker_ext_ip" ]] || fail "Worker node ${WORKER_NODE} still has ExternalIP (${worker_ext_ip}) after annotation removal"
  log "Worker node ${WORKER_NODE} ExternalIP removed cleanly."
fi

# ---------------------------------------------------------------------------
# 5. Test CCM LoadBalancer management (Service type=LoadBalancer)
# ---------------------------------------------------------------------------
if [[ "$SKIP_LB" == false ]]; then
  log "Creating Service e2e-lb (type: LoadBalancer)..."
  cat <<EOF | kubectl apply --validate=false -f -
apiVersion: v1
kind: Service
metadata:
  name: e2e-lb
  namespace: ${NAMESPACE}
spec:
  type: LoadBalancer
  selector:
    app: e2e-app
  ports:
    - name: http
      port: 80
      targetPort: 80
EOF

  lb_ip=""
  for _ in $(seq 1 60); do
    lb_ip="$(kubectl get svc e2e-lb -n "${NAMESPACE}" -o jsonpath='{.status.loadBalancer.ingress[0].ip}')"
    if [[ -n "$lb_ip" ]]; then
      break
    fi
    sleep 5
  done
  [[ -n "$lb_ip" ]] || fail "Service e2e-lb did not receive external LoadBalancer IP"

  lb_id="$(kubectl get svc e2e-lb -n "${NAMESPACE}" -o jsonpath='{.metadata.annotations.clo\.ru/loadbalancer-id}')"
  [[ -n "$lb_id" ]] || fail "Service e2e-lb missing clo.ru/loadbalancer-id annotation"
  log "Service e2e-lb provisioned (lb_id=${lb_id}, external_ip=${lb_ip})."

  log "Waiting for HTTP response from http://${lb_ip}/ (timeout 180s)..."
  lb_resp=""
  for _ in $(seq 1 36); do
    lb_resp="$(curl -sS --max-time 5 "http://${lb_ip}/" 2>/dev/null | tr -d '\r\n' || true)"
    if [[ "$lb_resp" == "clo-e2e-ok" ]]; then
      break
    fi
    sleep 5
  done
  [[ "$lb_resp" == "clo-e2e-ok" ]] || fail "LoadBalancer http://${lb_ip}/ did not return 'clo-e2e-ok' (last response: '${lb_resp}')"
  log "LoadBalancer HTTP check succeeded (${lb_resp})."

  log "Deleting Service e2e-lb..."
  kubectl delete svc e2e-lb -n "${NAMESPACE}" --wait=true --timeout=180s
fi

log "All e2e tests passed!"
