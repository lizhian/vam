# vam 工程地图

先按 [领域词表](../GLOSSARY.md) 找业务概念，再按下表选修改位置。历史取舍见 [ADR](adr/)，执行记录与待确认项见 [治理进度](architecture-progress.md)。

## 运行路径与模块所有权

箭头表示源码依赖。省略标准库与第三方包。跨层依赖由 [架构测试](../architecture_test.go) 检查，规则见 [ADR 0014](adr/0014-architecture-checks.md)。完整的当前边可用 `go list -f '{{.ImportPath}} {{join .Imports " "}}' ./...` 复核。

```text
main → storage, library, skillinstall, domain, instructions, projects, settings, shell
shell → pages, pages/{skills,agentsmd,projects,settings}, kit, domain, projects, settings
pages/skills    → pages, kit, icons, domain
pages/agentsmd  → pages, kit, icons, instructions, previewimage
pages/projects  → pages, kit, icons, projects, instructions
pages/settings  → pages, kit, settings
pages → kit, domain
kit → icons, version
projects → instructions, domain, storage, sqlitefile
library → domain, storage, sqlitefile
skillinstall → domain, storage
instructions, settings → storage
storage → domain
domain, sqlitefile, previewimage, icons, version → 无仓内依赖
```

| 修改对象 | 权威位置及接口 | 派生数据与约束 |
|---|---|---|
| 启动、关窗与空闲退出 | `main` 解析 home、执行迁移并注入具体路径，`shell.Shell` 组装页面和 Viva 事件，持有主题、导航和单次定时器 | 迁移冲突只显示错误。输入重置倒计时，忙碌时等待，对话框等待用户决定时暂停空闲退出，手动关窗检查未保存草稿 |
| 技能来源与技能文档 | `domain` 的来源归一化、安全名、技能身份 `SkillRef`、文档解析和链接重写 | 区分安装地址、判重身份、磁盘名与显示名。网址保留原地址和历史完整哈希目录。见 ADR 0005、0008、0009 |
| 安装与更新 | `library.Library` 管理目录和切换时序，`domain.Installer` 由 `skillinstall.Npx` 实现 | 只信任临时目录内的准备结果。来源级发布，更新失败须保留原内容，批量允许部分成功 |
| 已安装、启用、过期 | `~/.vam/skills` 为已安装内容，`storage.RecordSourceAddress` 与 `ReadSourceAddress` 通过 `.source.json` 保存网址、已确认的歧义仓库地址、迁移原名或已确认的本机名称，`storage.SkillLinks` 按实际受管软链判断启用，SQLite 的 `expired_skills` 保存手动过期 | `skill_sources`、`skills` 可重建。过期元数据不可读时不得新增启用。见 ADR 0001、0003、0006 |
| SQLite 文件与权限 | `sqlitefile` 只接收文件路径，由其构造 URI 并选择只读或可写打开模式 | 只有技能库可以使用可写入口。模式、查询、事务与版本迁移归各自的数据所有者。其他文件存储不会链接 SQLite 驱动 |
| 指令片段 | `instructions.Snapshot` 管顺序和合并，`instructions.Store` 管 `agentsmd/library.json`、接管和生成 | 编辑草稿归页面，`view.json` 只存视图。生成前保存意图，写前复核摘要。外部变化暂停，恢复绑定所见版本。见 ADR 0007 |
| 项目与临时对话目录 | `projects.Manager` 管 `projects/projects.json`、发现、选择、同步和每项目 `outputs` 快照 | 工具元数据只读。全局继承不删除选择，过期或移除撤销选择。离线保留清理责任。项目原有指令仅存在此项目。见 [Projects 契约](projects.md) |
| 软件设置 | `settings.Store` 持久化 `settings.json`，`settings.Settings` 定义默认值与范围 | 设置页持有本次会话值与输入中间态。窗口只缓存派生的计时时长。保存失败仍在本次会话生效并显示错误。缺省值和显式输入的越界值语义不同 |
| 设计系统 | `kit` 管主题、导航、开关、弹窗和图标按钮，`icons/svg` 为图形源，`go generate ./internal/icons` 生成图标定义，`pages.Page` 与 `pages.CloseGuard` 为窗口约定，见 [ADR 0015](adr/0015-page-lifecycle.md) | 页面持有输入、选中、布局缓存与稳定 ID，并通过 `pages.FolderOpener` 异步打开由业务模块定位的目录。开关保留禁用、混合状态和读屏标签。绘制不做持续轮询 |
| 编辑器远程图片 | AGENTS.md 页从 Markdown 解析结果收集引用，`previewimage.Batch` 约束请求、超时、解码和结果交付 | 仅手动加载，按批次隔离。窗口线程持有当前文档的位图与布局。见 [ADR 0016](adr/0016-preview-image-loading.md) |
| 只读文档 | `domain.Document.WithHeading` 生成正文和声明。`pages.Reader` 持有布局、滚动、选择和链接 | 每帧消费一次布局位置。Skills 可打开技能内关联文档，Projects 只允许外部跳转。AGENTS.md 编辑器保留独立的编辑、联动滚动和按需图片处理 |
| 数据目录与迁移 | `storage` 管 `~/.vam`、旧目录和迁移冲突 | 迁根只从 `projects.PathsForMigration` 接收通过 `projects.Open` 同一套规则验证的项目路径。旧名、旧链接及快照版本是已有数据契约。迁移顺序见 ADR 0002、0004、0005、0010 |
| 打包和版本 | [发布流程](releases.md)、`tools/release.py`、`go.mod` | 开发版本以 viva.toml 的 app.version 为准，CI 检查 Go 内嵌版本。发布时由标签同步两个文件。目标为 macOS、Linux、Windows 各 amd64、arm64 |

## 变更如何传递

- 全局技能操作在技能库完成。页面取新快照，窗口合并变更信号，在窗口线程的 `Wake` 中让项目检查实际输出，绘制不承担同步职责。后台安装、更新和图片加载只在工作期间运行，发布结果后唤醒窗口。
- 指令编辑先保存片段，再按需生成全局输出。项目只消费已保存片段。共享片段按公共顺序排列，项目私有保留内容在前。两种输出使用同一份冲突恢复协议。
- 项目发现从 `CODEX_HOME`、`PI_CODING_AGENT_DIR` 或各自默认目录读取。`projects/history.go` 汇总工具记录。Codex 每行依次取毫秒与秒级活跃时间，再退到更新时间。没有有效索引时间才使用会话文件时间。Pi 用最新会话文件时间。两端取更新者。`projects/discovery.go` 只在合并后核对目录并归组，临时对话目录按最长前缀优先于 Git worktree 分组。分组不改变项目身份。
- 安装通过 `PATH` 和 `SHELL` 查找 npx，登录环境探测有超时。远程图片显式加载，有超时、数量、字节和像素上限。无账号、网络鉴权服务或后台守护进程。访问权来自运行用户，核心保护是路径范围、文件归属和接管确认。
- 进程级错误走标准日志，操作错误交给调用页，部分成功返回逐项结果。只有已持久化的意图允许在启动或同步时重试。外部冲突等待明确选择。

## 已收敛的重复实现与验证入口

下表按改动范围选择最小验证集。表中 Go 路径相对 `internal/`，在仓库根执行 `go test -count=1 ./internal/包名`。跨包改动同时执行 `go test -run '^TestArchitecture' .`。

| 旧实现或风险 | 现行入口与保留的差异 | 先验证 |
|---|---|---|
| 窗口猜测主目录，测试可能碰到真实配置 | 启动入口注入 `storage.Paths` 和各模块配置。全局路径与项目目录的离线策略分开 | 根包、`shell`、`storage` |
| 各处重复拼写软链和判断归属 | `storage.SkillLinks` 检查实际目标，按调用意图区分开关、回滚、迁移和清理 | `storage`、`library`、`projects` |
| 启动与运行期各自推断旧名，部分清单触发错误清理 | `storage` 核实链接、地址和改名记录。`domain.Source.Unconfirmed` 允许读文档，禁止按该名称同步或写入，即使暂无可读技能也保留标志 | `library`、`projects` |
| 安装和更新各自抓取目录，更新中断后备份难辨 | `library` 共用抓取、检查、暂存步骤。初装要求目标空闲，替换保留交换证据和回滚路径 | `library`、`skillinstall` |
| 多处重复文件提交和数据库连接选项 | `storage` 提交同目录临时文件，编码及冲突由各存储所有者负责。`sqlitefile` 管连接，业务包拥有各自的查询 | `storage`、`sqlitefile`、变更的存储包 |
| 项目迁移另读一套 JSON，保存失败仍改变内存选择 | `projects` 解析同一快照，保存成功后才发布选择。同步时按项目分别报告技能与指令错误 | `projects`、`storage`、`shell` |
| 多处计算片段顺序，编辑草稿和已保存内容容易混用 | `instructions` 管片段、摘要和冲突处理。编辑器拥有草稿，项目保留自己的原始指令和生成快照 | `instructions`、`projects`、`pages/agentsmd` |
| 页面重复输入、阅读和后台结果处理 | `pages` 管页面契约和只读阅读器。`shell` 分发事件，页面在唤醒时接收结果。远程图片由 `previewimage` 控制成本 | 目标页面、`shell`，网络图片另测 `previewimage` |
| 图标路径、开关样式和主题重复维护 | 修改 SVG 源后重新生成，交互与颜色规则归 `kit`，页面保留自身业务状态 | `icons`、`kit`、`shell` |
| 构建矩阵、上传匹配和校验各列一份文件名 | `tools/release.py` 提供实际矩阵，测试独立列出公开下载名，工作流只调度和授权 | `python3 -B -m unittest discover -s tools` |

## 并行修改

按业务对象划分并行任务。同一存储格式或共享接口的变更，由一个任务负责定义、迁移和契约测试。其他任务可以分别修改页面、具体安装器、工具发现或发布流程。不要在不同页面复制新的数据解析或权限判断。跨模块先约定可观察行为及失败结果，再改接口和全部调用方。全局与项目的策略差异用各自的契约测试保护。修改 UI 时用 Viva driver 检查焦点、快捷键、点击区域与布局。常规验证运行 `go vet ./...` 和 `go test -count=1 ./...`，涉及后台任务时加 `go test -race ./...`。带 `manual` 的测试会执行真实 npx 并联网，单独运行。
