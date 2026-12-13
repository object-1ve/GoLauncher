# GoLauncher

用 Go 与 [MyGo](https://github.com/egoist/mygo) 原生 UI 重写的 Windows 应用启动器与文件管理器，前身是 Tauri + Vue 版的 [OopsLauncher](https://github.com/object-1ve/OopsLauncher)。

界面由 Go 直接绘制，不使用 WebView，也不依赖 cgo；常驻系统托盘，数据保存在本地 SQLite 与 JSON 文件中。

## 功能

### 启动器

- 拖拽文件、文件夹或 `.lnk` 快捷方式到分类即可添加；快捷方式自动解析目标与启动参数，并提取系统图标。
- 双击启动；`.exe` 以自身目录为工作目录，需要管理员权限时自动走 UAC 提权。
- 右键菜单：打开、在窗口中定位、在终端打开、复制路径、打开方式、编辑信息（显示名 / 备注 / 启动参数）、置顶、复制到其他分类、删除。
- 分类管理：新建、重命名、删除；拖动图标到侧边栏即可移动到对应分类。
- 可从旧版 OopsLauncher 导入分类及分类中的文件；按分类 ID / 名称合并，重复导入会跳过已有数据。
- “全部文件”聚合所有分类；置顶条目单独分组。
- 排序：名称、打开次数、添加时间，均支持升降序。
- 分组：不分组、按文件类型、按首字母。
- 全局搜索浮层，跨分类按名称与路径过滤，回车打开。
- “开始菜单”分类扫描全局开始菜单中的 `.lnk`，跳过卸载项，按“目标 + 参数”去重。
- 失效条目半透明显示。

### 文件管理器

- 从“此电脑”浏览磁盘，支持面包屑导航与后退。
- 图标 / 列表视图；按名称、大小、修改时间排序。
- 重命名（`F2`）、新建文件 / 文件夹、复制、剪切、粘贴。
- 删除到回收站；拖拽文件到窗口即复制到当前目录。
- 路径收藏栏，记录打开次数。
- 按需递归计算文件夹大小，结果缓存在 SQLite 中。
- 右键将任意文件或文件夹添加到启动器分类。

### 系统集成

- 托盘常驻：单击显示 / 隐藏窗口，托盘菜单可显示主窗口或退出。
- 单实例运行：再次启动时唤起已运行的窗口。
- 关闭窗口时可选择最小化到托盘，而非退出。
- 开机自启通过 Windows 登录计划任务实现，可按设置以 `--minimized` 静默启动；会清理旧版遗留的 `HKCU\...\Run` 启动项。
- 全局快捷键可自定义，默认值见下表。
- 可隐藏任务栏图标，或在启动文件后自动隐藏窗口。
- 无边框窗口与自绘标题栏；主窗口禁用切换动画，设置窗口移除系统菜单。
- 自动更新入口基于 MyGo Updater；需在 `mygo.json` 中配置更新地址，并在构建时提供签名私钥（`MYGO_UPDATER_PRIVATE_KEY`）后生效。

### 外观

- 浅色、深色、跟随系统三种主题。
- 可调图标大小、侧边栏宽度、窗口透明度。
- 可选择是否在图标下显示文件名。

## 技术栈

| 层 | 实现 |
| --- | --- |
| 语言 | Go 1.27.3 |
| UI | MyGo v0.11.1 原生 UI，无 WebView、无 cgo |
| 数据库 | `modernc.org/sqlite`（纯 Go SQLite），WAL 模式 |
| Windows 集成 | `golang.org/x/sys/windows`、手写 COM vtable（`IShellLink`）、`ShellExecuteW` |
| 持久化 | SQLite + `settings.json` + `launcher_state.json` |

## 项目结构

```text
.
├── main.go                 # 应用入口：单实例、窗口、托盘、快捷键
├── internal/
│   ├── app/                # UI 与应用状态（启动器、资源管理器、设置、动作）
│   ├── model/              # 领域类型、默认设置、设置校验
│   ├── store/              # SQLite + JSON 持久化与旧库迁移
│   ├── fsx/                # 文件操作、目录枚举、格式化
│   └── win/                # Windows 集成（快捷方式、图标、启动、自启）
├── resources/icon.png      # 应用图标
├── mygo.json               # MyGo 打包配置
└── build/                  # 构建产物（已忽略）
```

## 开发

环境要求：

- Windows 10/11 x64（完整功能）
- Go 1.27.3 或更高版本

不需要 Node.js、Rust 或 WebView2。

```bash
git clone https://github.com/object-1ve/GoLauncher.git
cd GoLauncher

# 开发运行
go run .

# 静默启动，仅显示托盘图标
go run . --minimized

# 运行测试
go test ./...
```

## 构建

```bash
go tool mygo build
```

产物输出到 `build/windows-amd64/`：

- `GoLauncher.exe`：可执行程序
- `icon.png`：随程序分发的资源

同时在 `build/windows-amd64/` 下生成 NSIS 安装包 `golauncher-setup-<version>-amd64.exe`（首次构建时 MyGo 会自动下载 NSIS）。常用参数：

```bash
# 只生成可执行文件，不打安装包
go tool mygo build -skip-installer

# 指定输出目录
go tool mygo build -o dist
```

## CI 与发布

推送到任意分支或推送 `v` 前缀的标签都会触发 `.github/workflows/release.yml`。工作流在 `windows-latest` 上运行测试、构建并上传 Actions artifact：

- `GoLauncher-<version>-windows-amd64.zip`：便携版
- `golauncher-setup-<version>-amd64.exe`：NSIS 安装包
- `SHA256SUMS.txt`：上述文件的 SHA-256 校验和

推送标签时还会创建 GitHub Release：

```bash
git tag v0.2.0
git push origin v0.2.0
```

标签构建使用标签版本（去掉 `v`）；分支构建使用 `mygo.json` 的 `version` 加 `-dev.<run_number>`，不会创建 Release。标签版本通过 `-version` 传给 `mygo build`，无需在发版前手动改 `mygo.json`。

## 数据目录

用户数据保存在 `%APPDATA%\GoLauncher\`：

| 文件 | 内容 |
| --- | --- |
| `oopslauncher.db` | 启动器条目、分类、收藏、文件夹大小缓存、设置表 |
| `settings.json` | 常规、外观、快捷键设置 |
| `launcher_state.json` | 当前分类、排序 / 分组方式、资源管理器路径 |

文件名与 JSON 结构沿用旧版 OopsLauncher，数据库启动时会自动补齐缺失列并重建旧版唯一索引。若从旧版迁移，将旧版的 `oopslauncher.db`、`settings.json`、`launcher_state.json` 放入上述目录即可继续使用。

也可以在“设置 → 常规 → 从 OopsLauncher 导入”或启动器空白处右键选择“从 OopsLauncher 导入…”：GoLauncher 会直接读取 `%APPDATA%\com.oopslauncher.app\oopslauncher.db`（OopsLauncher 本身没有导出功能），合并其中的用户分类和文件，不导入开始菜单条目，现有数据不会被删除。导入后可在开始菜单分类中点“刷新程序列表”重建。

## 默认快捷键

可在“设置 → 快捷键”中修改或清除。

| 功能 | 默认快捷键 |
| --- | --- |
| 显示 / 隐藏主窗口 | `Alt+Shift+Space` |
| 复制当前时间 | `Alt+T` |
| 发送测试通知 | `Ctrl+Alt+N` |

## 已知限制

- 完整功能仅在 Windows 上实现；其他平台可以编译，但文件启动、图标提取、快捷方式解析、回收站等能力为空实现。
- 开始菜单只扫描全局目录 `C:\ProgramData\Microsoft\Windows\Start Menu\Programs`，不扫描当前用户的开始菜单。
- 启动器主视图目前只有图标网格；资源管理器支持图标 / 列表切换。
- 本仓库的 `mygo.json` 尚未配置自动更新，构建后的“检查更新”会提示未启用。
