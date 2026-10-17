# LCG Go Single v1.1.0-rc5 — 第七轮专项代码审查报告

**日期：** 2026-10-15  
**审查对象：** `lcg-go-debian-alpine-v1.1.0-rc5-complete (1).tar.gz`（包内 `main.go`、`main_test.go`、`network_safety_test.go`、`install.sh`、`tests/test_install.py`、`tests/vm_acceptance.sh`、`.github/workflows/verify.yml`、`README.md`、`CHANGELOG-REVIEW.md`）  
**归档指纹：** SHA256 `21ae5f47c75400b99aecbecce315206837bc8b8cf3969db94ec6258a6a93c650`（5,972,589 字节，67 个 tar 条目，包内 `SHA256SUMS` 共 66 项文件清单）。  
**审查结论：** 维持候选版（Release Candidate），暂不建议直接用于生产 VPS。rc5 已有效闭合第六轮报告指出的「恢复检查、禁自启重启协调、离线编辑、启用前快照」四个入口的只读保留网络检查一致性问题（`inspectReservedNetwork`）；但本轮全量深入审查新发现 **4 项 P1 级缺陷、4 项 P2 级缺陷与 6 项 P3 级改进项**，其中包含在线升级提前开启自启、双栈 `sshd` IPv4-mapped IPv6 地址导致路由预检失败、无静态 `SSHClients` 时重启后开机自启必败，以及 `tests/test_install.py` 在非 root 环境（含 GitHub Actions 默认 runner）下的失败与回滚测试假阳性。

## 1. 归档完整性、前轮闭合复核与本次独立验证记录

| 检查维度 | 执行命令与核验内容 | 实测结果 |
|---|---|---|
| SHA256 清单核验 | `sha256sum -c SHA256SUMS`（覆盖源码、双架构静态 ELF、脚本、文档及验证记录共 66 项） | **66 项全部通过（OK）** |
| 二进制与脚本语法 | `./dist/lcg-linux-amd64 version`；`sh -n install.sh tests/vm_acceptance.sh` | 输出 `LCG Go Single v1.1.0-rc5`；Shell 语法检查 **PASS** |
| 第六轮问题闭合复核 | 审查 `main.go:1127-1197`（`inspectReservedNetwork`、`reservedNetworkLine`、`noReservedLinks`）及 `network_safety_test.go` | **已闭合**：四个安全入口统一复用只读检查，精确匹配 `lcg-tun` token 并拒绝异常 JSON |
| Python 安装模拟（原版） | 在非 root 环境（`uid=1235`）直接执行 `python3 -m unittest -v tests/test_install.py` | **FAIL**：13 个子用例因未桩化 `id -u` 报错退出；3 个回滚用例出现**假阳性 PASS** |
| Python 安装模拟（补桩后） | 在临时副本补充 `id` 替身（返回 `0`）后重跑 7 个测试方法 / 19 组 Debian+Alpine 组合 | **PASS**（7 个方法 / 19 组模拟全部通过，耗时 50.382 秒） |

## 2. 本轮发现问题总览

| 等级 | 文件与行号 | 缺陷摘要 | 实际影响 |
|---|---|---|---|
| **P1-01** | `install.sh:255-259`、`main.go:1837-1858, 2018` | 运行中且原自启开启（`ACTIVE=yes, ENABLED=yes`）升级时，在 180 秒确认前就提前启用了开机自启 | 未确认窗口期内已开启自启；且 `confirmEnable()` 读取到的 `previousBoot` 为 `true`，确认超时回退后仍保留自启 |
| **P1-02** | `main.go:814-830`、`main.go:894-910` | `captureNetwork()` 解析 `ss -Htn` 未归一化双栈 `sshd` 的 `::ffff:a.b.c.d` 地址及 `%ifname` | 双栈监听 `[::]:22` 的系统上，IPv4 SSH 会话被当成 IPv6 执行 `ip -6 route get ::ffff:...`，导致启用失败 |
| **P1-03** | `main.go:871-914`、`main.go:2645-2654` | 无静态 `SSHClients`（如 `sudo sh install.sh` 剥离 `SSH_CONNECTION`）时，在线启用成功但重启后自启必败 | 开机阶段尚无已建立的 SSH 会话，`len(snap.Probes)==0` 导致 `guard-up` 报错退出，代理开机启动失败 |
| **P1-04** | `tests/test_install.py:68-104`、`.github/workflows/verify.yml:35` | `test_install.py` 未桩化 `id -u` 导致非 root 环境（含 GitHub Actions CI）失败，且 3 个回滚测试存在假阳性 | `install.sh` 在第 5 行提前退出返回 `1` 时未修改任何文件，`fail=True` 分支误判回滚成功 |
| **P2-01** | `main.go:473, 804-809`、`main.go:287-291` | IPv6 `SSHClients`（`/128`）被混入仅配置了 IPv4 地址的 TUN `route_exclude_address`，且测试覆盖率为 0% | IPv4/IPv6 地址族配置混用；`guardNFT` 的 IPv6 客户端白名单分支完全无测试覆盖；`validateState` 未校验主机掩码 |
| **P2-02** | `main.go:960-976`、`main.go:2015-2023` | `guardUp()` / `startupConfig()` 未检查 `rollback.json`（`Kind=="recovery"`）及 `tx.Ready` | 恢复告警挂起期间若触发 `guard-up`，`captureNetwork()` 会覆盖原始 `network-before.json` 快照基线 |
| **P2-03** | `main.go:1208-1240`、`main.go:1875-1901` | `network-before.json` 永不清理，且已停机状态下执行 `disable` / `recover` 仍先写 `recovery` 告警再探测 | 代理早已停机时运行 `disable` / `recover` 或升级，若历史快照路由或 IPify 探测异常，会将健康停机系统锁入待恢复状态 |
| **P2-04** | `main.go:2489-2493`、`main.go:2534-2602` | 交互菜单 `menu()` 在 stdin EOF（`Ctrl+D` 或 SSH 断线）时死循环占满 100% CPU；菜单项 2/3 存在交互缺陷 | SSH 会话断开或按 `Ctrl+D` 时进程不退出，高速循环请求本地 API 并刷屏；无用户名仍强制读密码 |
| **P3-01~06** | `main.go` / `install.sh` 多处 | Alpine 识别方式不一致、`ownedRule` 未兼容表号 `254`、删节点未清 `LastExitIP`、`protect` 无法清空旧客户端 IP 等 | 特定环境或运维操作顺序下引发状态残留或规则清理误判 |

## 3. P1 级缺陷深度剖析与修复方案

### 3.1 [P1-01] 运行中升级在确认前提前开启自启，且确认失败回退逻辑拿到错误基线

- **位置：** `install.sh:255-259`、`main.go:1837-1858`、`main.go:2015-2023`
- **现象与机理：**
  1. 在 `install.sh:255-259` 中，安装脚本按如下顺序恢复升级前的自启与运行状态：
     ```sh
     if [ "$ENABLED" = yes ]; then boot_service lcg-go enable; else boot_service lcg-go disable; fi
     if [ "$BOT_ENABLED" = yes ]; then boot_service lcg-go-bot enable; else boot_service lcg-go-bot disable; fi
     if [ "$ACTIVE" = yes ]; then
      /usr/local/bin/lcg upgrade-enable "$ENABLED"
      echo '已恢复原运行状态并启动独立180秒回滚。...'
     fi
     ```
     当升级前 `ACTIVE=yes` 且 `ENABLED=yes` 时，第 255 行在调用 `lcg upgrade-enable yes` **之前**就已经执行了 `boot_service lcg-go enable`（即 `systemctl enable lcg-go` 或 `rc-update add lcg-go default`）。这导致在 180 秒未确认窗口期内，服务实际上已经处于开机自启启用状态。
  2. 在 `main.go:1837-1858` 的 `confirmEnable()` 中：
     ```go
     previousBoot, e := bootEnabled()
     ...
     if e = boot(startupOp(*tx.BootEnabled)); e != nil {
         return errors.Join(e, boot(startupOp(previousBoot)))
     }
     if expired(a) {
         return errors.Join(errors.New("开机启动操作完成时确认已超时，请 recover"), boot(startupOp(previousBoot)))
     }
     ```
     `confirmEnable()` 原本的设计意图是在确认通过时才应用 `*tx.BootEnabled`，并在确认超时或提交失败时回退到 `previousBoot`。但由于 `install.sh:255` 已经提前将系统自启改成了 `true`，`confirmEnable()` 读取到的 `previousBoot` 也是 `true`；一旦确认期间超时或 `finishTransaction` 写盘失败，回退操作 `boot(startupOp(previousBoot))` 依然会将服务自启保持为 `enable`。
  3. 同时，`startupConfig()`（`main.go:2018`）仅拦截 `!tx.Committed && (tx.Kind == "offline" || tx.WasRunning)`。而 `lcg upgrade-enable` 创建的事务 `tx.Kind == "upgrade"` 且 `tx.WasRunning == false`（因为 `install.sh:140` 先停止了旧服务），若在 180 秒未确认窗口内宿主机发生重启，开机自启触发的 `guard-up` 不会被 `startupConfig()` 拦截。
- **修复建议：**
  - 在 `install.sh:255` 中，仅当 `ACTIVE=no` 时才直接按 `$ENABLED` 设置 `boot_service lcg-go`；当 `ACTIVE=yes` 时保持 `lcg-go` 自启为 `disable`（由第 148 行 `recover` 确保），完全交由 `lcg upgrade-enable "$ENABLED"` 记录目标策略，并在管理员执行 `lcg confirm` 验证通过后由 `confirmEnable()` 开启自启。
  - 在 `startupConfig()` 中对 `tx.Ready && !tx.Committed` 的遗留未确认在线事务同样拒绝再次执行 `guard-up`。

### 3.2 [P1-02] `captureNetwork()` 解析 `ss -Htn` 未处理双栈 `sshd` 的 IPv4-mapped IPv6 地址（`::ffff:a.b.c.d`）及 `%ifname` 作用域

- **位置：** `main.go:814-830`（`routeWithMark`）、`main.go:894-910`（`captureNetwork`）
- **现象与机理：**
  - Debian 与 Alpine 默认的 OpenSSH 配置（`ListenAddress ::` 且 `net.ipv6.bindv6only=0`）使用双栈套接字接收 IPv4 与 IPv6 连接。此时 `ss -Htn state established` 输出的本地与对端地址通常形如 `[::ffff:192.0.2.1]:22` 和 `[::ffff:198.51.100.7]:54321`（在绑定接口或链路本地场景下还会带有 `%eth0` 作用域后缀）。
  - `captureNetwork()` 使用 `net.SplitHostPort` 拆出 `local = "::ffff:192.0.2.1"`、`peer = "::ffff:198.51.100.7"` 后直接传给 `routeWithMark()`：
    ```go
    func routeWithMark(p RouteProbe, mark int) (RoutePath, error) {
        fam := "-4"
        if strings.Contains(p.Peer, ":") {
            fam = "-6"
        }
        args := []string{fam, "-j", "route", "get", p.Peer}
    ```
  - 因为 `"::ffff:198.51.100.7"` 含有冒号 `:`，`routeWithMark()` 将其误判为 IPv6（`fam = "-6"`），进而调用 `ip -6 -j route get ::ffff:198.51.100.7 from ::ffff:192.0.2.1 ipproto tcp sport 22 dport 54321`。在未启用公网 IPv6 路由的 VPS 上该命令直接返回 `RTNETLINK answers: Network is unreachable`，即便有 IPv6 路由也会查询错误的协议族路由表，导致 `lcg enable` / `guard-up` 直接失败。
- **修复建议：**
  - 在解析 `ss -Htn` 地址以及 `sshEnvironment()` 时，先剥离 `%zone`（或通过 `netip.ParseAddr` 解析后取 `addr.WithZone("").Unmap()`），将 `::ffff:a.b.c.d` 统一归一化为标准 IPv4 地址字符串；在 `routeWithMark()` 中使用 `netip.ParseAddr(p.Peer)` 后的 `.Unmap().Is6()` 判断协议族。

### 3.3 [P1-03] `SSHClients` 为空时在线 `enable` 可凭当前 `ss` 会话通过，但系统重启后开机自启必然失败

- **位置：** `main.go:871-914`（`captureNetwork`）、`main.go:2645-2654`（`initState`）、`main.go:2580-2582`（`menu`）
- **现象与机理：**
  - 管理员通过 `sudo sh install.sh` 安装时，`sudo` 默认 `env_reset` 会清除 `SSH_CONNECTION` 环境变量；或者通过云平台 VNC/Serial 控制台执行安装时，同样不存在 `SSH_CONNECTION`。此时 `lcg init` 初始化的 `state.json` 中 `SSHClients` 为空切片 `[]`。此外，交互菜单项 8 也提示 `当前管理员公网IP (为空则不增加固定IP规则)`。
  - 当管理员在 SSH 会话中执行 `lcg enable` 时，尽管 `s.SSHClients` 为空，`captureNetwork()` 通过 `ss -Htn state established` 抓取到了当前正在操作的这条 SSH 连接，使得 `len(snap.Probes) == 1`，从而顺利完成 `lcg enable` 与 `lcg confirm` 并开启 `lcg-go.service` 开机自启。
  - 然而当 VPS **重启**时，`lcg-go.service` 在开机阶段执行 `ExecStartPre=/usr/local/bin/lcg guard-up`。此时尚无任何外部 SSH 会话建立（`ss -Htn state established` 无匹配行），且 `s.SSHClients` 为空，导致 `captureNetwork()` 命中第 912 行：
    ```go
    if len(snap.Probes) == 0 {
        return snap, errors.New("未检测到管理IP；请先 lcg protect SSH_PORT CLIENT_IP")
    }
    ```
  - `guard-up` 报错退出后，由于 `lcg-go.service` 设置了 `Restart=no`，代理服务开机启动直接失败并停留在 `failed` 状态，宿主机退回原生直连并在 90 秒后触发持续健康告警。
- **修复建议：**
  - 方案 A（严格）：在 `enableWithPolicy()` 或 `confirmEnable()` 开启自启前强制要求 `len(s.SSHClients) > 0`，并在菜单项 8 提示中明确管理 IP 必填（`initState()` 若未读到 `SSH_CONNECTION` 也可尝试从 `ss -Htn` 自动回填）。
  - 方案 B（兼容动态管理 IP）：在 `captureNetwork()` 中，若 `len(s.SSHClients) == 0` 且 `ss` 无活跃 SSH 连接，但存在前次持久化在 `state.json` 或 `network-before.json` 中的探测目标，允许开机 `guard-up` 完成基础回程校验。

### 3.4 [P1-04] `tests/test_install.py` 未桩化 `id` 导致非 root 环境（含 GitHub Actions CI）失败，且 3 个故障回滚测试存在假阳性（False Positive）

- **位置：** `tests/test_install.py:68-104`、`install.sh:5`、`.github/workflows/verify.yml:35`
- **现象与复现证据：**
  1. `install.sh:5` 要求 `[ "$(id -u)" -eq 0 ] || { echo '请以 root 运行 install.sh' >&2; exit 1; }`。但 `tests/test_install.py:68` 仅在 `binpath` 中创建了 `['apk','apt-get','sing-box','systemctl','rc-service','rc-update','supervise-daemon']` 替身，**未桩化 `id`**。
  2. 在非 root 环境（包括本审查沙箱 `uid=1235` 以及 `.github/workflows/verify.yml` 第 35 行 `ubuntu-latest` 的默认 `runner` 用户 `uid=1001`）运行 `python3 -m unittest -v tests/test_install.py` 时，正向安装与升级的 13 个子用例全部失败：
     ```text
     AssertionError: 1 != 0 : 请以 root 运行 install.sh
     Ran 7 tests in 0.562s — FAILED (failures=13)
     ```
  3. **假阳性缺陷（False Positive）：** 在同一非 root 运行中，`test_failed_active_upgrade_restores_running_service`、`test_failed_new_watchdog_start_restores_migrated_timer`、`test_failed_upgrade_restores_old_files_and_watchdog` 这 **3 个故障回滚测试却全部报告 `ok`**。查看 `tests/test_install.py:88-104`：
     ```python
     if fail:
      self.assertNotEqual(proc.returncode,0,proc.stdout+proc.stderr)
      self.assertEqual((root/'etc/lcg-go/state.json').read_bytes(),marker)
      self.assertEqual('lcg-go' in actual['active'],active)
      self.assertEqual('lcg-go' in actual['enabled'],enabled)
      self.assertEqual(wd in actual['active'],watch)
      self.assertEqual(wd in actual['enabled'],watch)
     ```
     由于 `run_case` 在启动 `install.sh` 前就已经将初始状态（`active`、`enabled`、`watch`、`marker`）写入了 `state.json` 和假根目录，当 `install.sh` 在第 5 行因非 root 立即 `exit 1` 时，`proc.returncode` 为 `1`（满足 `assertNotEqual(..., 0)`），且脚本根本没有执行到任何修改步骤，文件自然保持原样。测试既没有检查 `actual['log']` 是否到达了故障注入点（`doctor` 或 `watchdog`），也没有检查 `rollback_install` 是否实际执行，从而把任何前置退出误判为“回滚成功”。
- **修复建议：**
  - 在 `tests/test_install.py` 的 `FAKE` 中增加 `if name=='id':done(0,'0')`，并将 `'id'` 加入第 68 行的替身列表（实测补充后 7 个测试 / 19 个子场景在非 root 下全部真实通过）。
  - 在 `if fail:` 分支中增加对 `actual['log']` 和 `proc.stderr` 的断言：验证 `安装失败，恢复旧管理程序/配置/服务` 出现在 `proc.stderr` 中，且 `actual['log']` 包含对应的故障触发命令（如 `['lcg', 'doctor']`）。

## 4. P2 级缺陷深度剖析与修复方案

### 4.1 [P2-01] IPv6 `SSHClients` 被混入仅 IPv4 的 TUN `route_exclude_address`，且测试覆盖率为 0%

- **位置：** `main.go:473`、`main.go:804-809`、`main.go:287-291`
- **现象与机理：**
  - `makeConfig()`（`main.go:473`）执行 `exclude = append(exclude, s.SSHClients...)`，将所有 `SSHClients` 直接追加到 `lcg-tun` 的 `route_exclude_address` 中，而 `lcg-tun` 的 `address` 仅配置了 IPv4 地址 `["172.19.77.1/30"]`。当 `SSHClients` 包含 IPv6 `/128` 地址时，会将 IPv6 CIDR 混入纯 IPv4 TUN 配置中。
  - 全量检索 `main_test.go` 与 `network_safety_test.go`，所有测试用例的 `SSHClients` 仅使用过 IPv4 `"192.0.2.7/32"`，没有任何测试覆盖 IPv6 `SSHClients`，导致 `guardNFT()` 第 804–809 行的 `ip6 daddr %s accept` 分支及 `captureNetwork()` 的 IPv6 管理客户端探测分支完全未被测试覆盖。
  - 此外，`validateState()`（`main.go:288`）仅检查 `netip.ParsePrefix(ip)`，允许写入 `/24` 等非单机前缀；直到 `captureNetwork()`（`main.go:876`）才拒绝 `prefix.Bits() != prefix.Addr().BitLen()`。
- **修复建议：**
  - 在 `makeConfig()` 中过滤 `s.SSHClients`，仅将 `p.Addr().Is4()` 的前缀加入 `exclude`；在 `validateState()` 中统一要求 `prefix.Bits() == prefix.Addr().BitLen()` 且非未指定地址（`!prefix.Addr().IsUnspecified()`）；补充包含 IPv6 `SSHClients`（如 `2001:db8::7/128`）的单元测试与 `TestRealSingBoxConfig` 校验。

### 4.2 [P2-02] `guardUp()` / `startupConfig()` 未检查 `rollback.json` 恢复告警，可能覆盖原始 `network-before.json` 快照

- **位置：** `main.go:960-976`、`main.go:2015-2023`
- **现象与机理：**
  - `guardUp()` 在启动前调用 `startupConfig(s)`，随后调用 `captureNetwork(s)` 将当前网络状态写入 `network-before.json`（`snapshotFile`）。
  - `startupConfig(s)` 只检查了 `transaction.json`（`journalFile`），完全没有检查 `rollback.json`（`alarmFile`）。若系统此前在停用或回退时因原生探测失败留下了 `Kind: "recovery"` 的 `rollback.json`（此时 `transaction.json` 可能已不存在），而管理员或外部操作触发了 `lcg guard-up` / `systemctl start lcg-go`，只要此时内核中无保留规则冲突，`captureNetwork(s)` 就会覆盖掉故障发生前的原始 `network-before.json` 快照。
- **修复建议：**
  - 在 `startupConfig()` 或 `guardUp()` 开头检查 `alarmFile`：若存在 `Kind == "recovery"` 的未完成恢复告警，立即拒绝启动并提示先执行 `lcg recover`。

### 4.3 [P2-03] `network-before.json` 永不清理，已停机状态下执行 `disable` / `recover` 易将健康系统锁入恢复告警状态

- **位置：** `main.go:1208-1240`、`main.go:1863-1902`、`install.sh:148`
- **现象与机理：**
  - 检索全仓库对 `snapshotFile` 的引用可见，`network-before.json` 仅在 `captureNetwork()` 中被写入，**在 `disable()` 或 `rollbackCheck()` 确认恢复成功后从不删除或标记失效**。
  - 当代理早已正常停用（`state.Active == false`，服务已停止，无 `guard.json` / `rollback.json` / `transaction.json`）时，若用户再次执行 `lcg disable`、`lcg recover`，或运行 `sh install.sh` 升级（第 148 行执行 `"$BIN" recover`），`disable()` 会在第 1875 行无条件调用 `ensureRecoveryAlarm()` **先在磁盘上创建 `rollback.json`（`Kind: "recovery"`）**，再去调用 `verifyRecoveredNetwork()`。
  - 此时 `verifyRecoveredNetwork()` 会读取同一次开机周期（`snap.BootID == bootID()`）早先遗留的 `network-before.json`，核对当时临时 SSH 会话客户端的路由及 `https://api4.ipify.org`。一旦此时外部 IPify 探测偶发超时，或早先临时 SSH 客户端路由发生变动，`disable()` 就会报错退出，并把新创建的 `rollback.json` 留在磁盘上，导致原本已干净停机的系统被锁入待恢复状态（一切离线修改和安装升级均被阻塞）。
- **修复建议：**
  - 当 `disable()` / `rollbackCheck()` 在服务已停止、网络残留清理及 `verifyRecoveredNetwork()` 全部通过并持久化 `Active = false` 后，清理或归档已消费的 `snapshotFile`；或者当调用 `disable()` 时若检测到系统原本已处于干净停机状态（`!s.Active && stopped()` 且无 `guard.json` / `rollback.json` / `transaction.json` 且 `inspectReservedNetwork()` 通过），无需写入新的 `recovery` alarm。

### 4.4 [P2-04] 交互菜单 `menu()` 在遇到 EOF（`Ctrl+D` 或 SSH 断线）时陷入 100% CPU 死循环，且菜单项 2/3 存在交互缺陷

- **位置：** `main.go:2489-2493`、`main.go:2534-2602`
- **现象与机理：**
  1. `prompt()` 忽略了 `bufio.Reader.ReadString('\n')` 的错误返回值：
     ```go
     func prompt(br *bufio.Reader, s string) string {
         fmt.Print(s)
         line, _ := br.ReadString('\n')
         return strings.TrimSpace(line)
     }
     ```
     当用户在交互菜单按 `Ctrl+D`（EOF）或 SSH 连接异常断开导致标准输入关闭时，`br.ReadString('\n')` 立即返回 `"", io.EOF`。`menu()` 中的 `for` 循环拿到空字符串 `""` 后进入 `default: fmt.Println("未识别的菜单编号")`，并在没有任何阻塞或休眠的情况下无限循环调用 `status()`（发起本地 HTTP 请求并读取多个状态文件）和打印菜单，占满单核 100% CPU。
  2. 菜单项 `2`（添加节点，`main.go:2552-2553`）在用户将 `用户名(可空)` 留空时，依然无条件调用 `secretPrompt(br, "密码(可空): ")`（而 CLI `lcg add` 仅在 `n.Username != ""` 时才提示输入密码）。
  3. 菜单项 `3`（测试节点，`main.go:2558-2570`）直接调用了硬编码的 `testNode(n)` 而非 `probeNode(n)`，且当输入的节点 ID 不存在时静默返回主菜单，没有任何错误提示。
- **修复建议：**
  - 在 `prompt()` 中捕获 `io.EOF`（当 `err != nil && len(line) == 0` 时安全退出菜单循环）；菜单项 `2` 仅在 `n.Username != ""` 时读取密码；菜单项 `3` 未匹配到节点时输出 `"节点不存在"`。

## 5. P3 级改进项与 rc6 推荐回归测试

| 编号 | 位置 | 问题说明 | 修复建议 |
|---|---|---|---|
| **P3-01** | `main.go:310-313` vs `install.sh:19` | **Alpine 识别方式不一致：** `install.sh` 与 `tests/vm_acceptance.sh` 均使用 `[ -f /etc/alpine-release ]`，而 `main.go` 的 `detectAlpine()` 使用 `strings.Contains(/etc/os-release, "ID=alpine")`（若存在引号 `ID="alpine"` 则无法匹配，且在 `test_install.py` 中模拟 Alpine 时 `/etc/os-release` 仍为 `ID=debian`） | 在 `detectAlpine()` 中优先检查 `/etc/alpine-release` 是否存在，或同时兼容 `ID=alpine` 与 `ID="alpine"` |
| **P3-02** | `main.go:728-745` | **`ownedRule()` 未兼容数字表号 `254`：** `inspectReservedNetwork()` 已使用 `ip -N` 兼容 `lookup 254`，但 `guardDown()` 调用 `ip rule show` 后由 `ownedRule()` 硬编码检查 `has("lookup", "main")`。若精简系统缺失 `/etc/iproute2/rt_tables` 导致输出 `lookup 254`，`guardDown()` 会拒绝删除自身规则 | 在 `ownedRule()` 中同时接受 `has("lookup", "main") \|\| has("lookup", "254")` |
| **P3-03** | `main.go:2192-2198` | **`removeNode()` 删除当前选中节点未清理 `LastExitIP`：** 当删除 `s.Selected` 节点并自动回退选中 `s.Nodes[0].ID` 或清空 `Selected` 时，`s.LastExitIP` 仍保留被删节点的旧出口 IP | 当 `s.Selected == id` 被移除时，同步将 `s.LastExitIP = ""` 置空 |
| **P3-04** | `main.go:2235-2241` | **`protect()` 无法清空已设置的固定管理 IP：** 当 `client == ""` 时，`protect()` 保留原 `s.SSHClients` 不变，与菜单项 8 提示语“为空则不增加固定IP规则”语义不符，且无法清除历史白名单 IP | 提供显式清空参数（如 `lcg protect PORT none`）或在交互菜单中区分“保持原值”与“清空固定 IP” |
| **P3-05** | `main.go:248-272` | **`validNode()` 对特殊 IPv4 地址过滤不足：** 仅检查 `a.Is4()`，未拒绝 `0.0.0.0`、`127.0.0.0/8`、多播地址、TUN 网段 `172.19.77.0/30` 以及控制平面硬编码 DNS `1.1.1.1`（若将 `1.1.1.1` 设为节点，会被加入 `route_exclude_address`） | 要求 `a.IsGlobalUnicast()` 且排除 `1.1.1.1` 与 `172.19.77.0/30` |
| **P3-06** | `install.sh:2, 28-45` | **安装脚本细节：** 第 2 行注释仍为 `LCG v1.1.0-rc2`；Debian 升级（`ACTIVE=yes`）时第 28 行 `apt-get update` 在第 140 行 `svc lcg-go stop` 之前运行，若此时旧代理节点故障会导致 `apt-get update` 超时中断升级 | 更新顶部版本注释；在升级场景先停旧代理再执行网络软件源操作 |

### 推荐新增的回归测试用例骨架（供 rc6 验证）

```go
func TestCaptureNetworkNormalizesIPv4MappedIPv6SSH(t *testing.T) {
	isolated(t)
	s := sample()
	s.SSHClients = nil
	nativeProbe = func() (string, error) { return "198.51.100.8", nil }
	run = func(name string, args ...string) (string, error) {
		cmd := strings.Join(args, " ")
		if name == "ip" && cmd == "-j link show" {
			return `[{"ifname":"eth0"}]`, nil
		}
		if name == "ss" {
			return "ESTAB 0 0 [::ffff:192.0.2.1]:2222 [::ffff:198.51.100.7]:54321\n", nil
		}
		if name == "ip" && strings.HasPrefix(cmd, "-4 -j route get 198.51.100.7 from 192.0.2.1 ") {
			return `[{"dev":"eth0","gateway":"192.0.2.254"}]`, nil
		}
		if name == "ip" && strings.HasPrefix(cmd, "-6 -j route get") {
			t.Fatalf("IPv4-mapped SSH peer wrongly queried as IPv6: %s", cmd)
		}
		return "", nil
	}
	if _, err := captureNetwork(s); err != nil {
		t.Fatal("failed to capture dual-stack IPv4-mapped SSH session:", err)
	}
}

func TestMakeConfigExcludesOnlyIPv4AndGuardNFTAllowsIPv6Client(t *testing.T) {
	s := sample()
	s.SSHClients = []string{"192.0.2.7/32", "2001:db8::7/128"}
	b, err := makeConfig(s, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "2001:db8::7/128") {
		t.Fatal("IPv6 CIDR must not be injected into IPv4-only TUN route_exclude_address")
	}
	nft := guardNFT(s, "owner")
	if !strings.Contains(nft, "ip6 daddr 2001:db8::7/128 accept") {
		t.Fatal("missing IPv6 SSHClient exception in guardNFT")
	}
}

func TestGuardUpRefusesPendingRecoveryAlarm(t *testing.T) {
	s := safetyFixture(t)
	run = safetyCommands(t, make([]string, 5), `[{"ifname":"eth0"}]`)
	if err := writeJSON(alarmFile, Alarm{Kind: "recovery", Deadline: 1}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(snapshotFile)
	if err := guardUp(); err == nil {
		t.Fatal("guardUp must reject start while recovery alarm is pending")
	}
	after, _ := os.ReadFile(snapshotFile)
	if !bytes.Equal(before, after) {
		t.Fatal("guardUp overwrote snapshot while recovery was pending")
	}
}
```

## 6. 交付结论

**维持候选版状态、暂不部署生产 VPS。** rc5 已经很好地闭合了第六轮审查关于四个安全入口统一只读保留网络检查的问题；但在「运行中升级的自启启用时机」「双栈 OpenSSH 会话地址解析」「重启后无静态管理 IP 时的开机自启」以及「非 root 安装模拟与回滚假阳性断言」四个关键环节仍存在需要优先收敛的 P1 缺陷。建议在 rc6 完成上述修正与负面回归测试后，再进入具备带外救援控制台（VNC / Serial Console）的 Debian 与 Alpine 真实 VPS 开展集成验收。
