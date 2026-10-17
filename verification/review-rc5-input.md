# LCG Go Single v1.1.0-rc4 — 第六轮专项代码审查报告

**日期：** 2026-10-10  
**审查对象：** `lcg-go-debian-alpine-v1.1.0-rc4-complete.tar(2).gz`、包内 `main.go` / `main_test.go` / `install.sh` / `tests/test_install.py`。  
**目标：** 延续第五轮，专门复核「恢复成功」「禁止自启后的状态协调」「离线修改安全门槛」是否采用一致且 fail-closed 的网络残留判定。  
**结论：** rc4 仍为候选版。第五轮两项已复现问题仍存在；**额外证实同一根因会让离线节点/保护配置修改在残留策略规则下继续进行**。建议 rc5 统一修复，而不是逐个调用点打补丁。没有发现本轮证据可证明的新 P0 代码缺陷；真实 VPS 的 P0 级验收门槛仍未关闭。

## 1. 完整性及独立测试记录

- TAR.GZ SHA256：`dd3b2d79ae682cc51b9eaadf34f6845836ba1fb56ea4216284ed1f5db5ba684f`，与提供的 rc4 修复说明一致；归档可读取 52 个条目。
- 包内 `SHA256SUMS` 的 **51 项校验全部通过**；本轮源码审查在解压副本中开展，原始安装包没有修改。
- `go test -race -count=1 ./...`：**PASS**，耗时约 2.43 秒；`go vet ./...`：**PASS**；`sh -n install.sh tests/vm_acceptance.sh`：**PASS**。
- 新增隔离负面用例：`TestReviewOfflineMutationMustRejectUntrackedPolicyRule`：**FAIL（按预期触发安全断言）**，说明当前版本错误地接受了应当拒绝的状态。测试临时放在审查副本，执行后已删除。
- 完整 Python 安装模拟：本轮未跑完，不能声称通过或失败。单独运行 `test_first_install_stays_disabled` **PASS**，耗时 **21.781 秒**，覆盖其 Debian / Alpine 子场景。环境执行较慢是一个合理解释，但没有足够证据把全套超时判定为程序死锁。
- 没有实际执行 sing-box TUN、真实 SSH 握手、SO_MARK、nftables/OpenRC/systemd 服务或 ARM64 硬件运行测试。

## 2. 本轮进一步确认：P1 — 离线安全判定遗漏策略路由残留

**位置：** `main.go:2050–2063`，函数 `offlineSafe()`；调用路径包括 `commitOffline()`（离线切换、添加/删除节点、SSH 保护设置）、`repair()` 和未完成离线事务恢复。

当前离线安全检查包括：

1. `state.Active == false`；
2. service manager 报告代理服务已停止；
3. `guard.json` 不存在；
4. `lcg-tun` 接口不存在（`noReservedLinks()`）。

但**没有调用 `rawNetwork()` 检查 IPv4/IPv6 策略规则、保留路由表、以及项目 nft 表**。因此在 guard 记录遗失而内核仍残留策略规则时，`offlineSafe()` 仍可能成功。`commitOffline()` 以此为前提，允许更新配置与状态。这与项目宣称的「离线更改必须有真实服务停止、无 guard / TUN / 网络残留」的安全边界不一致。

**独立负面测试条件：**

- 持久化状态为 inactive；
- systemd 返回 `inactive`；
- `ip -j link show` 返回 `[]`，无 `lcg-tun`；
- 没有 `guard.json`；
- 模拟 `ip -N -4 rule show` 存在：

```text
100: from all ipproto tcp sport 22 lookup 254
```

**观察结果：** `offlineSafe(s)` 返回 `nil`。测试断言要求返回错误，因此失败，日志为：

```text
--- FAIL: TestReviewOfflineMutationMustRejectUntrackedPolicyRule
    review_followup_test.go:20: P1: offlineSafe accepts stale project SSH policy rule, despite no guard metadata
```

**影响与等级：** P1。该场景不会直接证明 SSH 必然断开；但它会允许在内核保护规则尚未清理的条件下更改持久化节点、SSH 保护规则或修复配置。其风险与第五轮「恢复成功误报」「重启 Active 协调误报」属于**同一套网络残留检测不一致的根因**，不宜将其包装为三个独立漏洞根因。

## 3. 第五轮问题复核（未被 rc4 修复）

| 等级 | 问题 | 本轮结论 |
|---|---|---|
| P1 | `verifyRecoveredNetwork()` 未识别无 guard 时 `pref 50` fwmark / `pref 100+` SSH 规则 | 源码未改，仍成立；第五轮已有隔离 FAIL 证据 |
| P2（影响重启安全判定） | `reconcileBootState()` 仅按当前 `SSHPorts` 个数检查 `100+`，遗漏历史较高优先级 | 源码未改，仍成立；第五轮已有隔离 FAIL 证据 |
| P1，同根因的新调用路径 | `offlineSafe()` 只核对服务、guard 文件、TUN 接口，不完整扫描策略规则 | 本轮新编隔离用例证实 |

涉及源码：`reservedNetworkLine()`（约 1137 行）、`verifyRecoveredNetwork()`（约 1180 行）、`reconcileBootState()`（约 1261 行）、`offlineSafe()`（约 2050 行）。

## 4. 具体修复方案（rc5 优先）

1. **统一只读残留检查函数：** 明确列出并检测 `lcg-tun`、路由表 `2022`、核心规则 `9000–9049`、管理 `fwmark` 保护 `pref 50`、SSH 保护的**整个保留优先级范围 `100–139`**、`inet lcg_go_ipv6`，同时分别覆盖 IPv4/IPv6；不能只按当前 `SSHPorts` 数组长度扫描。
2. **所有入口使用同一判定：** `verifyRecoveredNetwork()`、`reconcileBootState()`、`offlineSafe()`、`captureNetwork()` 的启用前检查应复用相同的保留资源识别逻辑，避免未来版本再次产生语义漂移。
3. **保守处理未知归属：** 缺失 `guard.json` 时，对与 LCG 预留资源冲突的项目/第三方规则只读报警并阻止“恢复完成”和离线修改；**不要猜测所有权，不要直接 flush 整份 nftables，也不要删除第三方规则**。
4. **失败记录与重试：** 保留 recovery alarm、网络快照和诊断文件，返回明确错误，不可将“服务已停止”自动等同于“网络已恢复”。重复 `recover` 应当幂等且不会清理不属于 LCG 的规则。
5. **补充负面回归：** 两个 IP family × `lookup main` / 数字 `254` × fwmark `50`、SSH `100` 与 `101`/`139`；覆盖 guard 丢失、旧端口缩减、合法第三方规则占用、恢复检查、状态协调、离线编辑四个调用路径；先 FAIL 再 PASS。
6. **实际验收：** 最终仍必须在有 VNC / Serial Console 的 Debian 与 Alpine 测试 VPS 验证不同云厂商下的 SSH 新连接、180 秒超时、TUN/route/nft 清理、重复 recovery、watchdog 停启及 IPv6 邻居发现。

## 5. 推荐给维护者的回归测试骨架

在现有 `main_test.go` 同包测试中使用项目已有 `isolated(t)`：

```go
func TestOfflineMustRejectOrphanSSHPolicyRule(t *testing.T) {
    isolated(t)
    s := sample()
    s.Active = false
    run = func(name string, args ...string) (string, error) {
        cmd := strings.Join(args, " ")
        if name == "systemctl" && cmd == "show lcg-go --property=ActiveState --value" {
            return "inactive", nil
        }
        if name == "ip" && cmd == "-j link show" {
            return "[]", nil
        }
        if name == "ip" && cmd == "-N -4 rule show" {
            return "100: from all ipproto tcp sport 22 lookup 254\n", nil
        }
        return "", fmt.Errorf("unexpected command %s %s", name, cmd)
    }
    if err := offlineSafe(s); err == nil {
        t.Fatal("orphan SSH policy rule must block offline mutation")
    }
}
```

当前版本运行此测试会 FAIL。修复后的版本应 PASS，同时不应回归其他 61 个顶层测试、启动超时与失败恢复语义。

## 6. 交付结论

**维持候选版、暂不部署正式 VPS。** 本轮提供了关于 `offlineSafe` 的新增独立复现证据；它扩大了第五轮同一根因的受影响范围，而非证明 SSH 必然断连。Go race / vet / 基础文件一致性良好，安装模拟至少一个方法成功；但真实网络与回滚验收缺失。建议先出 rc5 并进行针对性复审，随后才开始真实 Debian/Alpine 集成验收。
