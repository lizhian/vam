# 数据目录迁移至 ~/.vam

应用和仓库由 Viva Agents Manager（`viva-agents-manager`）更名为 `vam` 后，本机数据目录同步由 `~/.viva-agents-manager` 迁移至 `~/.vam`（取代 [ADR-0001](0001-skills-on-disk-sqlite-as-index.md) 与 [ADR-0007](0007-agentsmd-from-instruction-snippets.md) 中的旧目录路径）。首次启动发现仅存在 `~/.viva-agents-manager` 时，执行原子 `os.Rename` 将整个目录迁至 `~/.vam`，不在旧路径留下兼容软链，避免长期残留旧名或由旧版应用并发写入同一 SQLite 索引。

## 考虑过的替代

- **保留 `~/.viva-agents-manager` 不迁或留下兼容软链**：可避免调整绝对路径软链，但数据目录与新应用名长期脱节；兼容软链还可能让仍在运行的旧版与新版同时打开同一份配置与 SQLite。
- **双目录并存时自动合并或优先 `~/.vam`**：新旧目录可能包含同名技能、不同步的 `sqlite.db` 过期标记或各自的 `projects.json` / `agentsmd/library.json`，静默合并或覆盖会丢失用户数据。

## 后果

- 若启动时 `~/.viva-agents-manager` 与 `~/.vam` 同时存在，应用拒绝合并或覆盖，立即打开冲突提示窗口列出两个路径，并停止打开和读写双方目录，等待用户手工处理后重启。
- 目录迁至 `~/.vam` 后，启动流程与 `projects.Manager.Sync()` 会幂等、原子地（同目录临时软链 + `os.Rename`）重写 `~/.agents/skills` 与 `projects.json` 中指向旧技能根目录的受管 `vam*` 软链（`vam@`、`vam_@_`、`vam___`）；这同时覆盖迁移中断恢复和离线项目恢复上线。
- 离线项目跳过不重建目录；项目内为软链的 `.agents` 或 `.agents/skills` 目录跳过不穿透；与受管前缀重名但非受管软链的文件或指向外部的软链保持原样并报告冲突。
- 升级运行新版 `vam` 前应先退出旧版 `Viva Agents Manager.app` 进程，避免运行中的旧进程继续向 `~/.viva-agents-manager` 写入而造成双目录冲突。
