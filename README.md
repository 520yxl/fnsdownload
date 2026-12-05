# 方舟下载器（飞牛原生下载器）

基于 Go + 迅雷官方 Linux x64 SDK + Thunder_auth 的 fnOS 原生桌面应用。

- **仅支持 x86_64 / amd64**，不构建 ARM64 版本。
- 不使用 Docker、Compose 或容器镜像。
- Go 实现 HTTP API、授权、任务管理和后台服务。
- Vue 3 静态前端嵌入 Go 服务，由飞牛桌面入口打开。
- 迅雷官方 Linux x64 SDK 通过 CGO 调用。
- FPK 内置 Go 二进制和 SDK 动态库，不依赖 NAS 预装 Go。
- 配置位于 `TRIM_PKGVAR/data`，下载文件位于应用共享目录。

## ED2K / 电驴

内置官方 aMule 3.2.0 Linux amd64 原生守护进程及 API，仅控制应用专属实例。新建下载支持 `ed2k://|file|...|/`，自动选择 aMule；设置页提供限速、连接数和网络状态。

ED2K 会上传本应用下载的数据，默认上传上限 32 KiB/s。只下载文件链接，不接受服务器链接作为下载任务。每个任务使用所选目录下的独立子目录，未完成分片保存在默认下载目录的 `Ark-ED2K/.parts`。仅移除记录和卸载应用数据均保留下载文件。首次下载会请求 eMule Security 的服务器/Kad 节点列表；能否下载取决于来源和网络连接状态。

CI 的真实进程测试验证启动、认证、任务控制和隔离；物理 fnOS NAS 的实际 ED2K 文件传输仍需验收。

## 本地开发
```bash
go test ./...
go vet ./...
GOOS=linux GOARCH=amd64 go build -o build/fnsdownload ./cmd/fnsdownload
```

启用迅雷 SDK 的构建需要官方 Linux x64 SDK 头文件和动态库，使用 `CGO_ENABLED=1 GOOS=linux GOARCH=amd64 -tags xunlei_sdk` 编译。

## 授权
Go 客户端按 Thunder_auth API v1 的 HMAC-SHA256 规范签名请求。产品 ID 为 `fnsdownload`，登录 Token 由授权中心在线下发，Scope 由服务端配置为 `xtask.p2sp` 与 `xindex.query`。严禁在 NAS 端保存迅雷官方 API Key。

## 原生 FPK
按照 FnDepot 参考包的原生 FPK 结构打包。生命周期脚本直接启动/停止 Go 服务。禁止 Docker、docker-project、Compose 和容器镜像。

## 验收
CI 编译通过不代表真实 SDK 可用。正式发布前必须在 x86_64 飞牛 NAS 验证安装、桌面入口、服务启动、授权、SDK 登录、HTTP(S) 下载、任务暂停/恢复、升级和卸载。

