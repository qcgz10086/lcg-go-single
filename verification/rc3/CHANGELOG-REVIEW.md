# LCG Go Single v1.1.0-rc3 最新复审修复说明

日期：2026-10-10。依据用户提供的 rc2 最新独立复审报告。
审查基线 tar.gz：5,863,087 字节，SHA256 `fffd3fcb20cfd91d4b46c494155cb5ba2ea21ea0570bd826fe85c8e74761d0a5`。

## 代码修正

| 最新审查项 | rc3 修改 | 回归证据 |
|---|---|---|
| P1-01 未完成在线切换可被 confirm 提交 | 在线事务明确区分 enable / switch / upgrade，离线保持 offline。只有 enable/upgrade 且 Ready 已持久化、启动前未运行的事务可确认。旧版无类型、未就绪、离线及切换事务拒绝确认并保留恢复记录 | API、config、state 三处中断在线切换；服务启动、state 写前/写后三处中断启用；无类型及未知类型拒绝 |
| P1-02 待确认分支未重验运行与持久状态 | 所有确认路径统一核对 Active、已记录 IPv4 出口、API selector、config/state、probeHost(LastExitIP)、带标记管理回程。验证失败保持 alarm/journal，自启修改前后再次检查截止时间 | selector/config/inactive/host/routes/缺失出口故障；重复确认 host/routes/缺失出口故障 |
| P1-03 升级确认改变原自启设置 | 安装器使用 upgrade-enable yes/no 传入旧策略；事务和 state 保存 boot_enabled。升级确认及重复确认均保留该值，普通 enable 仍在确认时启用自启 | Debian/Alpine × 自启开/关，真实 Go CLI 启动→确认→重复确认（OS/API/探测依赖模拟）；安装脚本传参及后续确认模拟 |
| P2-01 Telegram 确认不能证明 SSH | /confirm 仅提示从新 SSH 会话执行 lcg confirm，不能提交事务；/help、/enable 提示同步更新 | 实际 botLoop 接收授权 /confirm，捕获回复，断言恢复记录仍存在 |
| P2-02 文档仅 ZIP 命令 | README 提供实际 rc3-complete.zip / rc3-complete.tar.gz 文件名、解压方式及外部 SHA256 校验 | 两个格式包含同一套文件；交付校验见外部完整性记录 |

## 本轮独立源码复审

修复后安排一次独立只读复审。复审发现的两个 Important 问题已以故障测试复现并修正：

1. 自启查询/修改耗时使确认越过截止时间：自启命令完成后再检查，超时恢复原自启策略并保留记录。
2. 提交日志替换成功但目录同步报错：检查实际磁盘提交标记；标记已发布时不恢复旧运行/自启策略，并报告同步或清理错误。标记未发布时仍恢复旧策略。测试在真实写入后注入同步错误，也覆盖写入前失败及 watchdog 后续清理。

测试先观察失败，再运行修正后的完整套件。本轮补充修正未安排第二次独立源码复审；由回归和完整套件验证。

## 已执行验证

| 验证 | 实际结果 | 范围 |
|---|---|---|
| Go race 完整套件 | 55 个顶层测试，54 PASS、1 SKIP、0 FAIL | 跳过 TestMarkedControlResolverAvoidsSystemStub：本环境 SO_MARK 无权限；不将跳过视为已验收 |
| sing-box | 真实 1.12.12，LCG_REQUIRE_CORE=1 配置检查通过 | 只证明核心配置解析，不证明真实 TUN 流量 |
| 安装模拟 | 7 个方法、19 组 Debian/Alpine 模拟组合通过 | 私有 fake root；服务和管理器 stub，非真实 init 系统执行 |
| 静态检查 | go vet、两个 shell 语法、CI YAML、3 个 systemd 单元 verify 通过 | 未启动真实 systemd/OpenRC 服务或远程 CI |
| 构建 | Go 1.27.2，amd64/arm64 静态 ELF；amd64 version 输出 rc3 | arm64 未在硬件执行 |

证据保存在 verification/go-test-rc3.json、go-test-rc3.txt、install-test-rc3.txt、environment-rc3.json、systemd-units-rc3.txt；*-red.txt 为失败复现记录，rc1/rc2 为历史证据。

## 包完整性与安装

ZIP 和 tar.gz 都先写临时 .part 文件，关闭归档、flush/fsync 后再原子改名发布。包内 SHA256SUMS 覆盖交付源码、静态二进制、脚本、文档与验证记录；外部 LCG-rc3-archives-SHA256SUMS.txt 校验下载包。保存后重新下载并核对完整字节、ZIP 中央目录/CRC、gzip/tar 和逐文件 SHA256，结果记录在交付修复说明中。

```sh
sha256sum -c LCG-rc3-archives-SHA256SUMS.txt
unzip lcg-go-debian-alpine-v1.1.0-rc3-complete.zip
# 或：tar -xzf lcg-go-debian-alpine-v1.1.0-rc3-complete.tar.gz
cd lcg-go-single
sh install.sh
lcg doctor
lcg
```

普通启动或运行中升级之后，必须在 180 秒内建立新 SSH 连接并执行 lcg confirm。旧版无类型未完成事务需 recover，不能强行确认；不要手动删除恢复记录。

## 尚未完成的验收

仍为候选版。没有真实 Debian/Alpine VM、远程新 SSH IPv4/IPv6、TUN/nft/SO_MARK、真实 180 秒恢复、代理断链控制平面或 ARM 硬件结果。tests/VM-ACCEPTANCE.md 和 opt-in 脚本提供验收入口，不能当作已通过。

宿主 IPv4 TCP 代理、管理/私网/控制平面直连例外与普通 UDP 限制保持既有范围。没有完整 IPv4 kill switch 或自动换节点，不宣称不会断 SSH、全机 DNS/IP 不泄漏或 Production Ready。
