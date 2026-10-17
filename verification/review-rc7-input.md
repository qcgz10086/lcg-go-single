# LCG Go Single v1.1.0-rc6 — 第八轮专项代码审查报告

**日期：** 2026-10-15  
**审查对象：** `lcg-go-debian-alpine-v1.1.0-rc6-complete.tar.gz`、`LCG-rc6-archives-SHA256SUMS.txt`、`LCG-Go-v1.1.0-rc6-修复与完整性说明.md`（含包内 `main.go`、`main_test.go`、`network_safety_test.go`、`rc6_lifecycle_test.go`、`rc6_network_test.go`、`rc6_misc_test.go`、`install.sh`、`tests/test_install.py`、`tests/vm_acceptance.sh`、`.github/workflows/verify.yml`、`README.md`、`CHANGELOG-REVIEW.md`）  
**归档指纹：** SHA256 `fb540e9f5f2292bddfe6805d23cb88f7ef4cab3673bf398db20f265fdac1386e`（6,071,975 字节，99 个文件条目，包内 `SHA256SUMS` 共 98 项清单）。  
**审查结论：** **第七轮报告指出的全部 14 项问题（4 项 P1、4 项 P2、6 项 P3）均已完整、高质闭合，未发现新增 P0 / P1 / P2 级代码缺陷。** 代码层面的静态逻辑、故障注入测试与非 root 安装模拟均已达到进入真实 Debian / Alpine 可销毁 VPS 开展实机集成验收的标准。

## 1. 归档完整性与独立验证记录

| 检查维度 | 执行命令与核验内容 | 实测结果 |
|---|---|---|
| 外部归档摘要核验 | 核对 `lcg-go-debian-alpine-v1.1.0-rc6-complete.tar.gz` 字节数与 SHA256 | **PASS**（6,071,975 字节，SHA256 与 `LCG-rc6-archives-SHA256SUMS.txt` 及修复说明完全一致） |
| 包内清单与结构核验 | `sha256sum -c SHA256SUMS`（共 98 项条目，无 `__pycache__` 等临时残留文件） | **98 项全部 OK** |
| 静态二进制与脚本语法 | `./dist/lcg-linux-amd64 version`；`sh -n install.sh tests/vm_acceptance.sh` | 输出 `LCG Go Single v1.1.0-rc6`；Shell 语法检查 **PASS** |
| 非 root 安装模拟实测 | 在本审查沙箱非 root 环境（`uid=1235`）直接运行 `python3 -m unittest -v tests/test_install.py` | **13 个测试方法（36 次模拟安装 + 3 次假 UID 1235 前置退出反例）全部 PASS**（耗时 93.023 秒） |
| 独立复核记录审查 | 审阅 `verification/review-rc6.md` 与 `rc6_lifecycle_test.go`（损坏 `state.json` 恢复与安装基线时机） | **已闭合**：`state.json` 损坏只取消快捷路径而不跳过停网恢复；安装回滚字节基线覆盖全部旧单元文件 |

## 2. 第七轮 14 项问题闭合复核表

| 编号 | 原问题等级与摘要 | rc6 修复实现位置 | 闭合状态与复核结论 |
|---|---|---|---|
| **P1-01** | 运行中且自启开启升级时，在 180 秒确认前提前启用了开机自启，且确认超时回退保留了自启 | `install.sh:120-123, 262`、`main.go:1793-1795, 2115-2137`、`rc6_lifecycle_test.go:32-53` | **已闭合**：升级停旧服务前先 `disable` 自启，仅在 `ACTIVE!=yes` 时直接恢复 `$ENABLED`；`enableWithPolicy` 启动前强制 `boot("disable")`，仅 `confirmEnable` 通过后应用目标策略 |
| **P1-02** | `captureNetwork()` 未归一化双栈 `sshd` 的 `::ffff:a.b.c.d` 地址、状态列差异及 `%zone` | `main.go:462, 841-888, 960-964`、`rc6_network_test.go:13-57` | **已闭合**：`normalizeRouteProbe` 将 `::ffff:` 还原为纯 IPv4，按 `peer.Is6()` 选择 `-4`/`-6`，保留实时 IPv6 `%zone` 为 `oif <zone>`，并用 `f[len(f)-2:]` 兼容不同 `ss` 列数 |
| **P1-03** | `SSHClients` 为空时在线 `enable` 可凭当前 `ss` 通过，但系统重启后开机自启必败 | `main.go:1757-1759, 1846-1848`、`rc6_lifecycle_test.go:55-103` | **已闭合**：采用严格方案 A，当 `bootPolicy == true`（普通启用或原自启开启的升级）时在探测与事务前强制要求 `len(s.SSHClients) > 0`，`validateConfirmation` 二次校验 |
| **P1-04** | `test_install.py` 未桩化 `id -u` 导致非 root 失败，且 3 个故障回滚测试存在假阳性 | `tests/test_install.py:20-23, 106-116, 167-185, 272-280` | **已闭合**：使用封闭 `PATH` 并桩化 `id`；`fail=True` 强制断言命中注入点 `failure_checkpoints`、输出回滚日志及执行 `recover`；新增 `fake_uid=1235` 反例测试 |
| **P2-01** | IPv6 `SSHClients` 被混入仅 IPv4 的 TUN `route_exclude_address`，且无测试覆盖 | `main.go:291-297, 495-500`、`rc6_network_test.go:59-113, 148-169` | **已闭合**：`makeConfig` 仅将 `a.Is4()` 加入 `exclude`；`validateState` 强制校验 `/32` 或 `/128` 且非未指定地址；新增混合地址族及真实 `sing-box` 校验测试 |
| **P2-02** | `guardUp()` / `startupConfig()` 未检查 `rollback.json` 恢复告警及 `tx.Ready` 状态 | `main.go:1009-1011, 2115-2141`、`rc6_lifecycle_test.go:105-155` | **已闭合**：新增 `startupAllowed()` 门禁，在 `guardUp()` 访问设备或捕获快照前拦截 `recovery` 告警、`tx.Ready`、过期或无告警的未提交事务 |
| **P2-03** | `network-before.json` 永不清理，已停机状态下执行 `disable`/`recover` 易误触发恢复锁死 | `main.go:1524-1536, 1961-1981`、`rc6_lifecycle_test.go:168-308` | **已闭合**：`finishRecovery` 在落盘 `Active=false` 后清理 `snapshotFile`；已干净停机且无挂起记录、只读网络检查通过时直接走快捷路径，不探测 IPify 或新建告警 |
| **P2-04** | 交互菜单 `menu()` 在 stdin EOF 时 100% CPU 死循环，且菜单项 2/3 存在交互缺陷 | `main.go:2611-2777`、`rc6_misc_test.go:15-64` | **已闭合**：`prompt` 传播 `io.EOF` 与读取错误，半表单立即中止；匿名节点跳过密码提示；菜单项 3 复用 `probeNode` 并对未知节点返回 `"节点不存在"` |
| **P3-01** | Alpine 识别方式在 `install.sh` 与 `main.go` 之间不一致，且未兼容引号 | `main.go:317-335`、`rc6_misc_test.go:66-88` | **已闭合**：`detectAlpineAt` 优先检查 `/etc/alpine-release` 常规文件，并精确解析 `os-release` 的 `ID` 键值（兼容单/双引号） |
| **P3-02** | `ownedRule()` 硬编码 `lookup main`，未兼容数字表号 `254` | `main.go:765`、`rc6_network_test.go:115-127` | **已闭合**：同时允许 `has("lookup", "main") \|\| has("lookup", "254")` |
| **P3-03** | `removeNode()` 删除当前选中节点时未清空旧节点的 `LastExitIP` | `main.go:2311`、`rc6_misc_test.go:90-111` | **已闭合**：删除 `s.Selected == id` 时同步置 `s.LastExitIP = ""` |
| **P3-04** | `protect()` 无法清空历史设置的固定 `SSHClients` | `main.go:2354-2363, 2745, 2949`、`rc6_misc_test.go:113-130` | **已闭合**：支持 `lcg protect PORT none` 显式清空（空字符串保留原值），并同步更新 CLI 与菜单说明 |
| **P3-05** | `validNode()` 未过滤回环、多播、未指定地址、TUN 网段及控制 DNS `1.1.1.1` | `main.go:259-261`、`rc6_network_test.go:129-146` | **已闭合**：强制要求 `a.IsGlobalUnicast()` 且排除 `1.1.1.1` 与 `172.19.77.0/30` |
| **P3-06** | `install.sh` 顶部注释版本滞后，且升级时在停用旧代理前执行在线软件源操作 | `install.sh:2, 120-155`、`tests/test_install.py:281-293` | **已闭合**：注释更新为 `rc6`；升级时先停用并 `recover` 旧代理，再执行 `apt-get` / `apk` / `curl` 依赖操作 |

## 3. rc6 新增改动深度审计与低风险观察项（P3 / 提示项）

本轮对 rc6 新增的 ~180 行产品代码及 3 个回归测试文件进行了逐行审查，**未发现任何新的 P0、P1 或 P2 级缺陷**。以下 3 项为极低优先级的边界细节观察（不影响进入实机 VPS 验收，可在后续版本按需微调）：

| 级别 | 位置 | 观察说明 | 可选优化建议 |
|---|---|---|---|
| **P3-A** | `main.go:291-297` | **静态 `SSHClients` 未显式拦截链路本地或回环地址：** `validateState()` 已拦截未指定地址（`0.0.0.0/32`、`::/128`）和非主机前缀，但若用户误将 `fe80::1/128`（无接口 zone 的链路本地地址）或 `127.0.0.1/32`、`::1/128` 传入 `lcg protect`，`validateState()` 会放行，直到 `captureNetwork()` 执行 `ip route get` 时失败（`README.md` 与 `CHANGELOG-REVIEW.md` 已明确说明固定管理目标需使用可路由地址） | 可在 `validateState()` 中进一步要求 `!p.Addr().IsLoopback() && !p.Addr().IsLinkLocalUnicast() && !p.Addr().IsMulticast()`，使错误在配置时即被清晰提示 |
| **P3-B** | `main.go:1782-1792` | **`enableWithPolicy()` 同步失败回退未顺带删除 `snapshotFile`：** 当 `enableWithPolicy()` 在 `service("start")` 之后（例如 `probeHost` 阶段）同步失败触发 `fail(cause)` 时，会执行 `stopNetwork()`、`restoreFiles(tx)`、`confirm()` 和 `removeIfExists(journalFile)`，但未像 `finishRecovery()` 一样调用 `removeIfExists(snapshotFile)`（由于 `disable()` 已有 `clean` 快捷路径，残留的快照不会再导致后续锁死，仅属于元数据清理对称性问题） | 可在 `enableWithPolicy()` 的 `fail` 闭包完成 `restoreFiles(tx)` 后同步调用 `removeIfExists(snapshotFile)` |
| **P3-C** | `main.go:841-858` | **纯 IPv4 绑定接口作用域（`a.b.c.d%ifname`）解析：** `normalizeRouteProbe()` 通过 `netip.ParseAddr` 完美支持了 `[::ffff:a.b.c.d]` 与 `[fe80::1%eth0]`；但若未来遇到使用 `SO_BINDTODEVICE` / VRF 的纯 IPv4 `sshd` 套接字，`ss -Htn` 可能输出 `192.0.2.1%eth0:22`，而 Go 标准库 `netip.ParseAddr` 不允许在纯 IPv4 字符串后带 `%zone` | 若需兼容 VRF 场景，可在不含 `:` 的地址字符串含 `%` 时先用 `strings.Cut(raw, "%")` 拆分出 IPv4 地址与 `oif` 接口名 |

## 4. 交付与下一阶段实机验收建议

1. **代码质量评估：** `v1.1.0-rc6` 的状态机闭环、异常恢复幂等性、网络残留只读门禁、双栈路由探测归一化以及安装器回滚测试真实性均已达到较高工程水准，**代码审查阶段的问题已全部清零**。
2. **准入实机验收：** 建议直接以 `v1.1.0-rc6` 作为基线，在具备带外控制台（VNC / Serial Console）的 Debian（systemd）与 Alpine（OpenRC）可销毁测试 VPS 上执行 `tests/VM-ACCEPTANCE.md` 及 `tests/vm_acceptance.sh` 所列的实机验收矩阵，完成真实内核网络与新 SSH 会话握手验证后即可定版发布 `v1.1.0`。
