# CLO Kubernetes Cloud Provider Code Review Style Guide

## Go (1.26 / Kubernetes v0.37.3 / cloapi-go-client v3)

* All Go files must be formatted with `gofmt`.
* Wrap errors with `%w` (`fmt.Errorf("...: %w", err)`) and preserve context cancellation/timeouts (`ctx`).
* Avoid data races on shared caches or maps; protect concurrent access with `sync.RWMutex` or `sync.Mutex` and verify with `go test -race ./...`.
* Close HTTP response bodies (`defer resp.Body.Close()`) and check `resp.Error` / `resp.OK` when using `cloapi-go-client/v3`.
* New logic and bug fixes must include unit tests covering both success and error paths.

## Security & Secrets

* Never commit API tokens, project UUIDs, kubeconfigs, SSH private keys, or container registry credentials.
* Keep cluster-specific overrides out of tracked files (`values.dev.yaml` is gitignored).

## Kubernetes & Helm (`helm-charts/cloudprovider/`)

* Control-plane components (`ccm`, `csi` controller, `ca`, `cluster-autoscaler`) must remain schedulable on `control-plane` nodes during cluster bootstrap (`nodeSelector` and `tolerations` for `node-role.kubernetes.io/control-plane` and `node.cloudprovider.kubernetes.io/uninitialized`).
* Preserve private registry pull secret support (`global.imagePullSecrets` and `global.imagePullSecret`) across `ccm`, `csi`, and `ca` workloads.

## Documentation & Commits

* PR titles and commit messages must follow Conventional Commits (`feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `ci`, `build`, `perf`).
* All documentation (`README.md`, `docs/*`, `examples/*/README.md`) must be in English.
* Changes to behavior, CLI flags, annotations/labels, or Helm values must update the corresponding file under `docs/` (`ccm.md`, `csi.md`, `ca.md`, `helm-chart.md`) and `README.md` when applicable.
