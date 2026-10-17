# LCG Go Single v1.1.0-rc2 第二轮审查修复说明

日期：2026-10-10  
依据：《LCG Go Single v1.1.0-rc1 第二轮独立代码审查报告》  
基线包 SHA256：`298b65c68f36575177d18176d6ffb278bff4cfcbeb0ed086f52ff03b9e3a463b`

## 交付结论

已完成下表对应的代码修正、故障回归、安装模拟、真实核心配置检查及静态双架构构建，发布为 **v1.1.0-rc2 候选版**。仍不标记 Production Ready。

报告的 P0 项是高后果的实机验收阻断，并非已复现的 timer 停摆。本轮替换了调度机制并提供服务级验收入口，**没有实际执行 Debian/Alpine VM 或远程 SSH/TUN 验收，P0 的验收条件仍未关闭**。包内 CI、VM 脚本是可执行入口，不是已获得的远程验证结果。

## 对应第二轮报告的修改

| 审查项 | rc2 已实现 | 验证与剩余条件 |
|---|---|---|
| P0 回滚失败后的持续重试 | Debian 改为独立常驻 `lcg-go-watchdog.service`，`Restart=always`、2 秒重启、禁启动速率封锁；循环记录错误后继续，独立于代理/Bot。迁移旧 timer，失败升级恢复原 timer 状态。Alpine 保留无限 respawn 的独立 supervise-daemon | 函数故障注入证明首次失败后继续至少 3 次重试；3 个 systemd 单元语法通过；VM 脚本可注入服务非零退出和清理错误。真实服务状态机验收尚未执行 |
| P1-01 确认后的健康监控 | 独立 watchdog 约 30 秒检测宿主出口、TUN DNS、IPv6 辅助探针和管理回程；记录最后成功出口、连续失败、错误及告警。连续 3 次失败默认只写日志/状态；显式 `health-policy native` 才停用代理，检查恢复并保存停用状态 | 默认 alert 不改变出口、显式 native 停用、成功清零、节点基线变化重新计数均有逻辑回归；实际代理断链和控制流量实测待做。没有自动换节点或 IPv4 kill switch |
| P1-02 网络差异与核心残留 | 只读比较规则、各表路由及 nft 快照，使用数字表 ID 避免别名遮蔽；核查 `lcg-tun`、表 2022、规则 9000~9049、项目 nft 表；启用前拒绝占用保留资源。保存 `recovery-check.json` | 检测 TUN / 路由残留，保留第三方合法变更的故障测试通过。只删除完整归属匹配的防护规则；不会自动清掉归属不明的 core 残留或覆盖整份旧 ruleset。真实异常退出 / 多网卡验收待做 |
| P1-03 离线跨文件事务 | add / remove / protect / 离线 switch 写 journal 后修改 config、state，提交后清理；失败恢复旧文件，恢复失败留下日志。最后节点配置删除错误必须返回。启动前核对 state/config，未完成离线事务拒绝加载，普通配置不一致时重新生成并 check | state 写失败、删除失败、崩溃窗口、自修复及未完成 journal 拒绝加载回归通过。离线修改/恢复还要求 state 停用、真实 service 停止、无 guard / TUN，不用 API 不可达作为停机证据 |
| P1-04 恢复完成条件 | 停止后复核服务、清理归属、管理原生回程、TUN/路由残留、系统 DNS 及原生 IPv4；启用前记录原 IP。无快照仍探测原生出口/DNS。失败保留 recovery 类型 alarm/journal，watchdog 重试；成功后才保存停用与清记录 | 故障保留、至少 3 次重试、无快照失败回归通过；旧 committed journal 不清掉新的恢复 alarm。管理端新 SSH 握手不能由本机探测证明，仍须另一客户端 |
| P2-01 无待确认任务静默成功 | 重复 confirm 核对 Active、自启、无 journal、selector 与持久配置，成功明确反馈；不一致返回错误 | 不一致状态回归通过；真实自启组合在 VM 验收 |
| P2-02 密码作为 argv | 拒绝 PASS 参数；有 USER 时用无回显交互密码输入；错误不回显被拒绝的参数 | 测试在任何节点探测/写入前拒绝密码参数，并检查错误不含密码 |
| P2-03 集成验收不足 | CI 真实 sing-box 1.12.12 核心必填、下载校验固定 SHA；`LCG_REQUIRE_CORE=1` 缺核心即失败，`LCG_REQUIRE_INTEGRATION=1` 还禁止 SO_MARK 能力跳过。提供人工触发 Debian/Alpine 自托管 disposable VM job、真实服务重试脚本及完整网络验收矩阵 | 核心配置检查已实际运行；两个严格门槛的缺能力环境均按预期失败而非跳过。真实双系统 VM、远程 CI、SSH、180 秒和 ARM 硬件验收未执行 |

## 独立源码复核后的补充修正

本轮安排了一次独立源码复核，重要发现已逐项修正并补测试；没有对最终修正再次进行独立复审。

- 首次安装在服务定义存在前不得调用完整 recover；升级仍在替换前做恢复核验。模拟器会对不存在的服务返回错误，避免再次掩盖此问题。
- 停用/自动回退创建独立 `kind=recovery` 的到期告警；旧的 committed journal 只清理所属确认任务，不会吞掉新恢复重试。
- state.Active、真实服务和 TUN/guard 共同确认离线条件；控制 API 失联或密钥异常不能使运行中的网络被离线修改。
- 没有快照也必须探测原生 DNS/IPv4；跨重启只记录过期快照，不用过期地址/回程强制覆盖当前系统。

## 本次实际验证

| 检查 | 结果 | 证明范围 |
|---|---|---|
| Go 回归、故障注入及 race | **44 个顶层测试：43 PASS / 1 SKIP / 0 FAIL** | OS 命令、服务和网络故障多数由替身注入；真实临时文件验证持久化 |
| 唯一跳过 | `TestMarkedControlResolverAvoidsSystemStub`：SO_MARK 权限不足 | 不能宣称控制标记传输已经实测成功 |
| go vet | 通过 | 静态检查 |
| 真实核心 | 官方 sing-box 1.12.12 linux amd64 的两个完整节点选择配置均通过 check | 只解析配置，未启动 TUN |
| 严格门槛 | 缺 core、缺 SO_MARK 均按预期返回失败，记录在 verification/ | 证明 CI 必需能力不会被跳过掩盖；不是完整集成运行 |
| 安装模拟 | 6 个测试方法 / 15 个 Debian、Alpine 组合通过 | 隔离假根目录与替身命令；含 doctor 失败、迁移后新 watchdog 启动失败、旧状态恢复 |
| shell / CI YAML | 两个 sh 文件语法通过，CI YAML 解析通过 | 没有执行远程 CI |
| systemd 单元 | 3 个生成单元通过 systemd-analyze verify | 没有启动真实 systemd 服务 |
| 编译 | amd64 / arm64 静态 ELF，amd64 version 输出 rc2 | arm64 未在相应硬件运行 |
| 包完整性 | 重建 SHA256SUMS，逐文件校验和 ZIP CRC 通过 | 证明包内一致性，非供应链安全保证 |

测试证据：`verification/go-test-rc2.json`、`go-test-rc2.txt`、`install-test-rc2.txt`、`environment-rc2.json`、`systemd-units-rc2.txt`。`verification/rc1/` 仅为前版历史记录。构建工具链 Go 1.27.2，模块声明 Go 1.23。

## 操作变化

```sh
unzip lcg-go-debian-alpine-v1.1.0-rc2.zip
cd lcg-go-single
sh install.sh
lcg doctor
lcg
```

运行中的升级会重新启用并开启 180 秒确认窗口；另一条新 SSH 会话检查后执行 `lcg confirm`。第一次安装仅开启独立 watchdog，不自动启用代理。不要把密码作为命令行参数。

```sh
lcg health-policy alert    # 默认；连续故障仅告警
lcg health-policy native   # 显式允许代理故障后使用原生 VPS 公网 IP
lcg status
lcg recover               # 未恢复时保留记录，可重试
```

健康告警写服务日志和状态，不主动发送 Telegram。原生 IPv4/DNS 用系统解析器及新 curl 请求检测 IPify；外部检测服务故障也会使恢复记录保留。没有快照时不能证明未记录的旧路径，跨重启不精确比对过期回程。不得手动删真实恢复记录或 flush 整份 nft ruleset。

## 实机验收尚未关闭

`tests/vm_acceptance.sh` 明确要求 disposable VM opt-in，可验证 watchdog 进程复活、Debian 首次非零退出后至少 3 次重启、两个系统的清理失败持续重试、解除注入后的恢复验证；本次只做了脚本语法检查。

完整矩阵在 `tests/VM-ACCEPTANCE.md`：双系统首次安装/升级/重启，IPv4/IPv6 新老 SSH，真实 180 秒超时，Bot 与 watchdog 重启，SOCKS5 和 CONNECT/443 HTTP，代理断链、残留规则、I/O故障、IPv6 网络维护及 Telegram 原生控制。应在有 VNC/Serial Console 的试验 VPS 保存证据后再考虑稳定版。

## 保留边界

主要代理宿主 IPv4 TCP；普通 UDP、Docker/CNI 转发路径、自动换节点和完整 IPv4 kill switch 没有新增。核心崩溃/停用可能恢复原生直连；IPv6 提供管理/维护例外和普通公网阻断，没有 IPv6 代理出口。本地 DNS / 私网等直连例外仍存在，不能宣称整机所有 DNS/IP 均不泄漏。Telegram 使用持久领取的至多一次语义，领取后崩溃可能遗漏命令。
