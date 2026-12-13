# ApiTool — API 调试工具

Postman 风格的桌面 API 调试工具，中文界面。用 [Viva](https://github.com/vivaui/viva) 框架（Go，GPU 渲染，无 WebView）构建，单文件、无依赖、启动即用。

![主界面](docs/screenshot-main.png)

<details>
<summary>更多截图</summary>

![历史面板](docs/screenshot-history.png)

![关于](docs/screenshot-about.png)

</details>

## 功能

- 多请求**标签页**：每个标签独立保留 URL/参数/头/体/响应，切换不丢状态，支持并发发送；工作区随应用持久化，重启恢复
- **认证助手**：Basic / Bearer / API Key / **OAuth 2.0**，自动合成请求头（可与手输头覆盖并存）；OAuth 支持客户端凭证、密码与授权码（PKCE + 本机回环，可自动刷新），Token 只缓存在内存；密码、Token 与密钥值默认遮罩；分组可设默认鉴权，成员请求自动继承，也可选“显式无鉴权”覆盖
- **Cookie 会话**：所有标签与集合运行共享一个 Cookie Jar，登录态自动保持；设置里有 Cookie 查看/清空入口
- **连接设置**：跳过 TLS 校验、自定义 CA、系统/手动/直连代理，统一接入请求客户端
- **连接调试**：WebSocket / SSE 会话，复用代理、TLS/CA 与 Cookie 设置；支持 Basic / Bearer / API Key 与自定义握手请求头，收发消息带时间戳记录
- 参数表 ↔ URL **双向同步**，中文友好的 URL 编码
- 请求体实时 **JSON 校验**（行列级错误定位）与格式化（Ctrl+B）
- **环境变量**（多套环境，`{{var}}` 全局替换，含请求体）
- 收藏**子分组**（嵌套、拖拽排序/移动、重命名级联、分组鉴权继承）、集合备份导出/导入
- **多格式导入导出**：Postman 集合（v2.1 导入/导出，含分组树、查询参数、请求头、各类请求体与 OAuth 2.0）、OpenAPI 3 / Swagger 2（JSON/YAML 导入，OpenAPI 3 导出）、浏览器/proxy HAR（导入/导出）；文件拖入窗口即可自动识别
- 集合**运行器** + 轻量**断言**（状态码 / 包含 / JSON 路径）：多轮迭代、请求间隔、失败重试、失败即停与手动停止，通过率统计；报告可复制 Markdown，或导出 JUnit XML / 独立 HTML
- 历史按日分组、删除/清空；响应快照条数、单条正文上限、是否保存响应头/正文均可配置（默认最近 50 条 × 128 KiB），Authorization/Cookie 默认脱敏，重新打开即可查看上次结果
- 响应 JSON 树形渲染、响应头表格、复制为 cURL/Go/JavaScript/Python/Java/C#/PHP/PowerShell/HTTPie、cURL 导入
- 6 套主题（浅色 / 深色 / 暖纸 / 深海 / 墨绿 / 暗紫）

## 快捷键

`Ctrl+Enter` 发送 · `Ctrl+S` 保存到收藏 · `Ctrl+T` 新标签 · `Ctrl+W` 关标签 · `Ctrl+N` 新请求 · `Ctrl+B` 格式化 JSON

## 构建

需要 Go 1.27+。仓库自带补丁版 Viva 框架（`third_party/viva`），克隆后无需额外步骤：

```sh
go build .                      # 直接构建（控制台子系统）
go test ./...                   # 全部测试
```

Windows 推荐用 `build.cmd`（GUI 子系统 + 图标资源）：

```sh
build.cmd                       # 产出 apitool.exe
```

`viva.toml` 支持 `go tool viva build` / `go tool viva dev`（热重载）。

## 三平台发布

推送 `v*` 标签后，GitHub Actions 自动构建并发布：

- `apitool-windows-amd64-setup.exe`（Windows 安装器：自选目录、快捷方式、可从系统设置卸载）
- `apitool-windows-amd64.exe` / `.zip`（免安装单文件）
- `apitool-linux-amd64` / `.tar.gz`
- `apitool-darwin-arm64` / `apitool-darwin-amd64`（macOS 需要 CGO，由 macOS runner 构建）

手动触发：Actions 页面 → Release → Run workflow。

## 数据

配置与数据存储在 `%AppData%/apitool/data.json`（收藏、历史、环境、打开的标签、主题、连接与历史设置）。Cookie 只保存在内存中，退出即失效。

## 结构

- `main.go` — 页面与模型（标签、收藏树、运行器、主题）
- `client.go` — HTTP 客户端（变量替换、认证头、multipart、TLS/代理）
- `oauth.go` — OAuth 2.0（三种授权、PKCE 回环、Token 缓存与刷新）
- `group_auth.go` — 分组级鉴权与继承解析
- `har.go` / `har_export.go` — HAR 导入与导出
- `openapi.go` / `openapi_export.go` — OpenAPI/Swagger 导入、OpenAPI 3 导出
- `postman.go` / `postman_export.go` — Postman 集合与环境导入、集合导出
- `codegen.go` / `codegen_extra.go` — 代码生成（cURL/Go/JS/Python/Java/C#/PHP/PowerShell/HTTPie）
- `report.go` — 运行报告（JUnit XML / HTML）
- `cookies.go` — 共享 Cookie 会话与管理
- `privacy.go` — 敏感响应头遮罩与历史脱敏
- `asserts.go` — 断言引擎（状态码 / 包含 / JSON 路径）
- `jsonview.go` — 响应 JSON 树
- `themes.go` — 主题预设
- `tools/patchicon` — Windows 资源图标补丁
- `third_party/viva` — Viva 框架（含本项目的补丁，随仓库分发）
