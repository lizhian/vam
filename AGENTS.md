## Agent skills

### Issue tracker

Issue 与 spec 以 GitHub issue 形式存放在 `lizhian/vam`，通过 `gh` CLI 操作。见 `docs/agents/issue-tracker.md`。

### Triage labels

五个标准 triage 角色，标签字符串与角色名一致：`needs-triage`、`needs-info`、`ready-for-agent`、`ready-for-human`、`wontfix`。见 `docs/agents/triage-labels.md`。

### Domain docs

单上下文（single-context）：仓库根目录的 `GLOSSARY.md` 与 `docs/adr/`。见 `docs/agents/domain.md`。

### Architecture

模块职责、状态所有权和验证入口见 [工程地图](docs/architecture.md)。新增内部包或跨包依赖时，核对 [允许的依赖方向](architecture_test.go)，执行 `go test -run '^TestArchitecture$' .`。
