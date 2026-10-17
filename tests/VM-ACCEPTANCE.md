# rc7 真实 VM 验收入口

本次没有执行本文件中的实机验收。单元测试、安装模拟和真实核心的配置解析均不能替代这些项目。

## 环境与自动入口

使用云控制台可救援、可销毁的 Debian/systemd 和 Alpine/OpenRC VM，各至少 amd64 一台；arm64 同样执行则可扩大覆盖。自托管 runner 必须使用 `lcg-disposable-vm` 与 `debian` 或 `alpine` 标签，已安装 Go、Python、真实 sing-box、rc7，节点和管理 IP 已配置，代理停用且没有恢复日志。Alpine runner 与 GitHub JS actions 兼容性由 runner 镜像提供；不兼容时从控制台直接运行下面命令。

```sh
sudo -E env LCG_REQUIRE_INTEGRATION=1 LCG_TEST_SING_BOX=/path/to/sing-box go test -race -v ./... -count=1
sudo env LCG_VM_TEST_ACK=disposable-vm sh tests/vm_acceptance.sh
```

`LCG_REQUIRE_CORE=1` 要求真实核心，缺少时失败。`LCG_REQUIRE_INTEGRATION=1` 还要求 SO_MARK 真正可用，能力不足必须失败。默认开发模式会明确记录跳过。CI 的 VM job 仅由人工 workflow_dispatch 勾选运行；本包没有申请或创建云资源。

`vm_acceptance.sh` 会停用代理、终止并验证 watchdog 复活；Debian 注入 ExecStart 非零退出，验证首次失败后至少 3 次服务重启；两个系统都注入损坏的清理记录，观察独立 watchdog 至少 3 次继续重试。解除注入后，必须通过原生网络检查才清除 alarm。保留真实路由、接口、nft、日志和恢复报告。它不会证明下表的完整网络验收。

## 必须另行执行并留存证据

| 项目 | 具体操作 | 通过证据 |
|---|---|---|
| SSH IPv4 / IPv6 | 原会话不断开，enable 后分别新建 IPv4、IPv6 SSH，确认后再试 | 客户端握手日志，ss 元组，前后管理回程 |
| 180 秒恢复 | enable 后不 confirm，停 Bot、重启 watchdog，等待真实窗口 | alarm 截止、watchdog 日志、停止与恢复报告；>=180 秒前后时间 |
| 在线节点断链 | confirm 后阻断代理地址（只影响该节点），alert / native 各测试 | 3 次健康失败、最后成功 IP；alert 保持运行，native 停用且恢复检查通过 |
| SOCKS5 与 CONNECT/443 HTTP | 各 enable / switch，HTTP 节点服务端只允许 443 | 宿主 IP、TUN DNS、代理服务端 CONNECT 日志 |
| 网络残留 | disposable VM 内分别保留 IPv4/IPv6 的 2022/9000、管理 50、历史 SSH 101/139 及项目 nft 表；缺失 guard、缩减端口后检查四个入口；再从控制台人工纠正 | 恢复、重启协调、离线修改、启用前检查均拒绝；alarm/快照/诊断保留。第三方占用保留资源只报警不删除；非保留规则保持可用；纠正后重复 recover 幂等 |
| 安装与升级 | 首装，rc1/rc2/rc3/rc4/rc5/rc6->rc7，各 active/enabled 组合；运行中且自启关闭的升级完成后新 SSH confirm，再核对；在 doctor 和服务启用阶段注入失败 | 文件 SHA、备份目录、旧/新 watchdog 状态、退出码；确认后仍运行且自启仍关闭，失败旧定义与状态复原 |
| 禁自启后的重启 | 运行=true、自启=false → 升级 → 新 SSH confirm → 保存 boot ID → 控制台重启 → watchdog 协调 → 离线 protect/remove | 新 boot ID、真实 service 停止、Active=false、BootEnabled=false、无 TUN/guard/保留规则，旧健康告警清零；节点及凭据保持 |
| 确认完整性 | 在线切换各写入阶段终止进程后 confirm；启动待确认时改变 selector/config/出口；Telegram /confirm | 拒绝提交，alarm/journal 保留；recover 或 watchdog 后恢复；Telegram 仅提示新 SSH |
| 崩溃与 I/O | state 写失败、最后节点 config 删除失败、跨文件窗口强制终止 | 下次 recover / 启动阻止不一致配置，旧文件一致 |
| IPv6 维护与阻断 | ND/MLD/DHCPv6、IPv6 SSH、普通公网 TCP 分别抓包 | 管理控制可用，普通公网请求失败，网络维护无回归 |
| Telegram 原生控制 | 代理断链后发送授权私聊恢复命令；抓 SO_MARK 路径 | 控制 DNS/HTTPS 从原接口出站，日志不含 Token |

无需覆盖其他软件的完整 nft ruleset；如有第三方合法改动，只记录差异。管理路由、原生 DNS/IPv4或 TUN 保留资源异常必须视为未恢复。新 SSH 是否可握手仍必须由另一客户端测试。


## rc6 禁自启重启的两阶段人工验收

只在可销毁 VM 执行，并保留带外控制台。先准备“代理运行中但实际服务自启关闭”的旧版本，执行 rc7 安装器；从另一客户端新建 SSH、登录成功后执行 `lcg confirm`。程序警告是人工验收提示，不能证明 SSH 会话新旧。

确认后核对 service 仍运行、实际自启关闭、state.Active=true、boot_enabled=false；记录 `/proc/sys/kernel/random/boot_id`，保存命令输出及 state 的脱敏摘要（不要公开节点密码或 Telegram Token）。从控制台手动重启 VM。

重启后先登录控制台或新 SSH，等待独立 watchdog 启动并检查：

- boot ID 确实改变；实际服务已停止，Debian 的 `systemctl is-enabled lcg-go` 为 disabled，Alpine 的 `rc-update show default` 不含 lcg-go。
- `state.json` 的 active=false、boot_enabled=false，节点和凭据未改变；health.json 连续失败=0、alert=false。
- `ip -j link show` 没有 lcg-tun，无 guard/alarm/transaction 记录；`ip -N -4 rule show`、`ip -N -4 route show table all` 及 IPv6 对应输出没有项目保留 TUN 资源、pref 50 和整个 pref 100~139；`nft list ruleset` 无项目防护表。
- 执行一次针对试验节点的离线 protect/remove，能够保存，并用 `sing-box check -c /etc/lcg-go/sing-box.json` 检查结果。

另做反例：保留 guard/TUN/项目规则、破坏服务查询、同一 boot ID 下异常退出核心。状态协调必须拒绝把这些场景报成正常停用；保留恢复证据，使用 recover 排查。此协调不修改服务或网络，不能代替原生 IPv4/DNS恢复验证。

本次仅提供流程和逻辑回归；没有执行上述真实重启或新 SSH 验收。

## rc6 第七轮补充实机矩阵（尚未执行）

- 原 active=true/enabled=true 升级后，确认前实际自启必须关闭；在确认窗口内重启，Ready 事务拒绝再次 guard-up；超时停用。确认完成才应用原自启策略。
- 从 sudo/控制台缺失 SSH_CONNECTION 且无静态管理目标时，开启自启必须在探测/启动前拒绝；配置目标后，从没有已建立 SSH 会话的启动阶段验证回程。
- 双栈 sshd 的 IPv4-mapped IPv6、带/不带状态列 ss 输出、IPv6 scoped live tuple 均检查实际 route get 命令与快照；静态 IPv6 /128 在 nft 中允许，但不混入 IPv4 TUN 排除网段。
- 已有恢复告警或 Ready 未确认事务时，直接启动不能改写原快照。恢复成功后快照消耗；干净停机再执行 disable/recover 时模拟 IPify 故障，不应新建恢复告警。
- 菜单 Ctrl+D、断线及未完成表单应退出；无用户名不读密码；未知节点给出提示；删除当前节点清除旧出口证据。
- 两个真实系统独立执行安装/依赖失败回滚；只有模拟测试通过不能证明真实服务和网络恢复。

## rc7 第八轮边界验收补充（尚未执行）

- 配置固定管理目标：回环、IPv4/IPv6 链路本地、多播应在 protect 阶段拒绝；原状态与配置不变。普通私网 IPv4、ULA 和公网 IPv6 仍按实际回程判断。
- 代理启动后的宿主出口校验失败：验证服务停止、自启关闭、旧文件恢复及快照消费；注入网络恢复、文件恢复或快照删除失败时，事务/告警保留并可重试。
- 使用 IPv4 绑定接口的 SSH 套接字，记录实际 ss 输出；核对未标记和带标记查询均保留接口与端口。IPv6 zone、IPv4-mapped 与普通双栈回归同步执行。此项只增加解析支持，VRF 策略和完整网络路径仍需独立验收。
