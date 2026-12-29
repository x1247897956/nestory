# Nestory 桌面端（macOS / 跨平台架构）

Nestory 桌面端基于 **Tauri v2（`desktop/`）+ 纯 Go 无 CGO 本地桌面网关 Sidecar（`cmd/noteapp-desktop`）+ 复用现有 React 19 前端（`web/`）** 构建，支持「本地开箱即用」与「远程连接自部署 Nestory」双模式无缝切换。

## 架构概览

1. **Tauri v2 桌面壳（`desktop/src-tauri`）**
   - 启动时拉起内置 `noteapp-desktop` Sidecar，读取 stdout 握手行 `NESTORY_DESKTOP_READY http://127.0.0.1:<port>` 后将主窗口导航至该本地地址；退出应用时自动终止子进程。
   - 启用 macOS 沉浸式标题栏（`Overlay` + `hiddenTitle`）、原生菜单栏（含 App 菜单、`⌘,` 跳转设置、以及确保 WKWebView 编辑器快捷键可用的完整 Edit 菜单）。
   - 通过初始化脚本向页面注入 `document.documentElement.dataset.desktopPlatform`（`macos` / `windows` / `linux`）与全局桥接对象 `window.__NESTORY_DESKTOP__`（`openDir`、`notify`）。
2. **Go 双模网关 Sidecar（`cmd/noteapp-desktop` + `internal/desktop`）**
   - 默认监听 `127.0.0.1:0` 随机空闲端口，按优先级从磁盘托管 `web/dist` 静态资源（带 SPA 深链回退）。
   - **本地模式（默认）**：直接进程内运行 `app.New(...)`、SQLite（`modernc.org/sqlite`）、邮件提醒调度器与本地自动快照备份调度器。
   - **远程模式**：将 `/api/v1/*`（除 `/api/v1/desktop/*` 本地控制接口外）流式反向代理至配置的远程 Nestory 服务器（`FlushInterval: -1`、`WriteTimeout: 0`），自动重写 `Host`/`Origin`、注入 `Authorization: Bearer <token>`，并确保 `GET /api/v1/config` 始终带 `"desktop": true`。

## 数据目录与配置持久化

默认应用数据目录：

- **macOS**：`~/Library/Application Support/Nestory`
- **Windows**：`%APPDATA%\Nestory`
- **Linux**：`$XDG_CONFIG_HOME/Nestory`（或 `~/.config/Nestory`）

目录下包含：

- `noteapp.db`：本地模式 SQLite 数据库
- `assets/`：本地模式上传附件
- `backups/`：自动快照备份目录（`nestory-auto-YYYYMMDD-HHMMSS.zip`）
- `desktop-config.json`（权限 `0600`）：保存连接模式（`local` / `remote`）、`remote_url` 与可选访问密钥（API 永不回显明文密钥）

## 远程连接与访问密钥

若需从桌面端连接已通过 Docker 部署的 Nestory 实例：

1. 在服务端 `.env` 中配置 `APP_ACCESS_TOKEN` 并更新容器（详见 [configuration.md](configuration.md)）。
2. 在桌面端打开 **设置 → 桌面连接模式**，切换为「远程服务器」，填写服务器 URL（如 `http://192.168.1.20:8080` 或 `https://nestory.example.com`）与访问密钥。
3. 点击 **测试连接** 验证连通性与密钥，确认后保存即可热切换至远程模式；随时可切回本地模式，本机数据与远程数据互不干扰。

## 本地开发与打包

### 仅校验编译（无需预构建前端或 Sidecar）

```sh
go vet ./...
go test -race -count=1 ./...
cargo check --manifest-path desktop/src-tauri/Cargo.toml
```

### 构建 Sidecar 与暂存前端资源

```sh
./scripts/build-desktop.sh
```

脚本会依次执行：

1. 构建 `web/dist`；
2. 编译纯 Go `cmd/noteapp-desktop` 至 `desktop/src-tauri/binaries/`；
3. 暂存 `web/dist` 至 `desktop/src-tauri/resources/web-dist/`；
4. 运行 `cargo check`。

如需生成 macOS `.app` / `.dmg` 安装包（需先安装 `cargo install tauri-cli --version ^2`）：

```sh
./scripts/build-desktop.sh --bundle
```

### 常用调试参数与环境变量

- `cmd/noteapp-desktop` 支持：`--addr`（`APP_ADDR`）、`--data-dir`（`APP_DATA_DIR`）、`--web-dist`（`APP_WEB_DIST`）
- Tauri 桌面壳支持：`NESTORY_SIDECAR_BIN` 指定自定义 Sidecar 可执行文件路径
