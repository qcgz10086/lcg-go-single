# LCG Go Single v1.1.0-rc5 第六轮专项审查修复说明

修复日期：2026-10-15。依据用户提供的《LCG Go Single v1.1.0-rc4 第六轮专项代码审查报告》（报告日期 2026-10-10）。报告原文保存在 verification/review-rc5-input.md。
基线 rc4 tar.gz SHA256：`dd3b2d79ae682cc51b9eaadf34f6845836ba1fb56ea4216284ed1f5db5ba684f`，52 个条目、51 项文件清单。原始归档和 rc4 源码备份未修改。

## 同一根因的统一修正

报告指出恢复成功、禁自启重启后的状态协调、离线修改使用不同的网络安全门槛。rc5 在 main.go 中增加共用的只读 `inspectReservedNetwork()`，四个入口都调用它；没有添加新的网络删除逻辑。

| 审查发现 | 修正 | 回归证据 |
|---|---|---|
| P1：无 guard 时，恢复检查遗漏管理/SSH 策略规则 | verifyRecoveredNetwork 使用共用检查；发现残留时写诊断并返回失败，保留恢复任务 | IPv4/IPv6 × main/254 × pref 50/100/101/139；实际 recovery 重试保留 alarm/journal/快照，外部纠正后成功，重复执行幂等 |
| P2：重启协调只按当前 SSHPorts 长度检查 | 无论当前只有一个端口，完整保留 100–139；有冲突不清除 Active/健康证据 | 与其余三个入口相同的矩阵；历史高优先级、未知归属、guard 丢失均拒绝 |
| P1：离线更改只检查停止状态、guard 和接口 | offlineSafe 使用共用规则/路由/nft 检查；commitOffline、repair、离线事务恢复继承同一门槛 | 离线切换、添加、删除、protect、repair、未完成离线事务恢复六类操作被拒绝，状态/配置/快照/日志字节不变 |
| 启用前检查语义漂移 | captureNetwork 使用同一检查，通过后才探测及保存新快照 | 四个入口共同覆盖所有资源冲突与查询失败 |

统一保留资源是：精确接口 `lcg-tun`、路由表 `2022`、核心规则优先级 `9000–9049`、管理保护优先级 `50`、完整 SSH 保护优先级 `100–139`、`inet lcg_go_ipv6`。IPv4/IPv6 分别检查；数字 `254` 与名称 `main` 都能识别。缺少 guard 不能推断内核干净，第三方占用保留资源也会被保守拒绝，但不推测所有权、不删除或 flush 规则。

非保留的第三方资源继续可用，规则/路由/nft 差异只记录诊断。网络查询失败不会当作空结果；已成功读取的段落保留供恢复诊断。服务停止、事务、自启策略和启动周期检查继续保留，不能单以服务停止宣告网络恢复。

## 独立源码复核

一次独立只读复核发现一个 Important 和一个 Minor：

1. 原分类器用子串匹配 lcg-tun，误拒绝 lcg-tunnel、lcg-tun2 等第三方接口。改为精确 token 匹配，同时覆盖只有路由或策略规则引用真正 lcg-tun 的场景。
2. 接口 JSON 为 null、记录缺少 ifname 或名称为空时被当作无接口。改为拒绝不完整结构；合法空数组仍允许。

新增用例先观察到 20 个子场景失败，再修正；独立复核者随后针对修正复查并重跑原先的 20 个独立复现，全部通过，未报告剩余可操作问题。该复核不包含归档或 VM 验收，详细范围见 verification/review-rc5.md。

## 已执行验证

| 验证 | 本环境结果 | 范围 |
|---|---|---|
| 完整 Go race | 67 个顶层测试：66 PASS、1 SKIP、0 FAIL；package 3.09 秒 | `-race -count=1`；SO_MARK 权限不足跳过 TestMarkedControlResolverAvoidsSystemStub |
| 新安全测试 | 6 个顶层测试；64 策略矩阵、40 资源矩阵、40 查询/结构失败、12 第三方边界、6 真实离线操作子用例及恢复重试 | OS/API 依赖模拟；持久文件使用真实临时目录；不把模拟重启称为实际重启 |
| sing-box 配置 | 真实 1.12.12，LCG_REQUIRE_CORE=1 检查通过 | 仅核心解析，不证明 TUN 流量 |
| 安装模拟 | 7 个方法、19 组 Debian/Alpine 模拟组合通过，11.423 秒 | 执行 `python3 -m unittest -v tests/test_install.py`；fake root 和服务 stub |
| 静态验证 | go vet、两个 shell 语法、CI YAML、3 个 systemd 单元语法通过 | 未运行真实 init 服务或远程 CI |
| 构建 | Go 1.27.2，amd64/arm64 静态 ELF；amd64 version 输出 rc5 | 未在 ARM 硬件执行 |

报告环境的完整 Python 安装测试未完成。本环境执行成功不代表复现了报告环境，也不宣称修正过一个已经证明的安装器死锁。

证据位于 verification/go-test-rc5.json、go-test-rc5.txt、install-test-rc5.txt、environment-rc5.json、static-checks-rc5.json、systemd-units-rc5.txt。rc5-red.txt 为最初安全缺陷复现；rc5-diagnostics-red.txt 为查询中断时诊断丢失的失败复现；rc5-review-red.txt 为独立复核发现的边界复现。rc5-first-full.json 记录旧离线恢复测试桩误拒新增只读查询的首次完整运行，该桩已精确允许查询命令并继续禁止网络修改；最终完整结果以 go-test-rc5.json 为准。rc1–rc4 为历史证据。

## 交付与完整性

ZIP/tar.gz 关闭归档并 flush/fsync 后原子改名，避免交付未写完的中央目录。包内 SHA256SUMS 覆盖源码、两个静态二进制、脚本、文档与验证记录；外部校验文件核对两个完整归档。最终保存后下载的字节一致性、中央目录/CRC、gzip/tar、逐文件哈希和大小写入外部交付说明。

```sh
sha256sum -c LCG-rc5-archives-SHA256SUMS.txt
unzip lcg-go-debian-alpine-v1.1.0-rc5-complete.zip
# 或：tar -xzf lcg-go-debian-alpine-v1.1.0-rc5-complete.tar.gz
cd lcg-go-single
sh install.sh
lcg doctor
lcg
```

## 尚未关闭的真实验收

仍为候选版。本轮没有真实 Debian/Alpine VPS、TUN/nft/SO_MARK、独立新 SSH IPv4/IPv6、180 秒超时、实际重启或 ARM 硬件结果。tests/VM-ACCEPTANCE.md 已加入 guard 缺失、历史高优先级、四个入口、第三方资源与重复恢复的验收矩阵。实际 VPS 验收完成前不作为正式部署结论。

lcg confirm 仍不能证明 SSH 会话新旧；必须另建 SSH 登录验证并保留 VNC/Serial Console。宿主 IPv4 TCP 代理、管理/私网/控制平面直连与普通 UDP 限制保持原有范围；没有完整 IPv4 kill switch，不保证全机 DNS/IP 不泄漏。
