# ARM64 实验构建

用户已授权增加 ARM64 支持；x86_64 构建独立保留。ARM64 不包含迅雷 SDK、Thunder_auth 产品凭据和迅雷引擎入口。

原生 Linux ARM64 构建 HTTP(S)、aria2、qBittorrent 5.2.4 与 aMule 3.2.0。所有引擎均为应用独立实例，不注册系统服务。

构建使用 Ubuntu 24.04 ARM64 主机，逐个检查 ELF 架构，并将所需最高 GLIBC 版本写入 build-info.txt 和安装前检查。目标 NAS 必须满足该版本要求。qBittorrent 及依赖使用仓库固定的官方源码和校验值构建；aMule 使用官方 ARM64 静态运行库。

CI 运行 Go 测试和 vet、真实引擎隔离测试、Cortex-A53 QEMU 启动检查、网关页面检查和官方 fnpack 打包。

当前暂无 ARM64 飞牛实机。构建通过不代表真实 NAS 安装、文件授权、下载和升级验收通过，交付包仅用于测试。

