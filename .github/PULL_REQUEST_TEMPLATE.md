## Summary

<!-- Briefly describe the changes and the motivation behind them. -->

## Type of Change

- [ ] `feat`: New feature
- [ ] `fix`: Bug fix
- [ ] `refactor`: Code refactoring
- [ ] `test`: Tests
- [ ] `docs`: Documentation
- [ ] `chore` / `ci` / `build`: Maintenance / CI / build

## Checklist

- [ ] PR title and commits follow [Conventional Commits](https://www.conventionalcommits.org/).
- [ ] `gofmt -l .` returns no unformatted files, and `go vet ./...` / `go test -race ./...` pass locally.
- [ ] If Helm charts were modified: `helm lint helm-charts/cloudprovider` and `helm template clo helm-charts/cloudprovider` pass.
- [ ] If Terraform examples were modified: `terraform fmt -check` and `terraform validate` pass.
- [ ] Relevant documentation under `docs/` and `README.md` has been updated (in English).
