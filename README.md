# LCG Go Single v1.1.0-rc7 — Debian / Alpine 多出口切换

根据 rc6 第八轮专项审查报告补齐三项边界细节的候选版。独立开源示例项目，不是 LazyCat-Global 官方版本或分支。一个静态 Go 管理程序 `lcg` 加一个 `sing-box` 核心；VPS 不需要 Go、Python、Docker。

## 功能与当前验证范围

- Debian / Ubuntu + systemd、Alpine + OpenRC；静态 amd64 / arm64 管理程序。
- SSH 数字菜单、Telegram 私聊控制；SOCKS5 / HTTP CONNECT 节点，支持认证。
- IPv4 TUN `auto_route`，selector / 本机 Clash API（127.0.0.1:19090，bearer secret）。
- DoH：通过选中代理连接数字地址 `1.1.1.1:443`，TLS 验证 `cloudflare-dns.com`，无启动 DNS 依赖。
- 独立常驻 systemd / OpenRC supervise-daemon watchdog；180 秒确认窗口，使用 boot ID 与系统 uptime，超时恢复失败会保留记录并重试。
- 保存原始路由和当前 SSH 会话；验证带实际 fwmark 的回程，路径发生改变时拒绝启用。
- 启用后、在线切换后核对宿主机 IPv4 出口、TUN DoH、IPv6 公网请求阻断与管理回程；故障保留可恢复事务记录。
- 离线增删节点、选择节点及 SSH 保护采用跨文件事务；启动前核对 state / config，拒绝未恢复事务。
- 停止后只读检查快照差异、TUN 残留、管理回程与原生 IPv4 / DNS；异常保留恢复告警和诊断。
- 确认后每约 30 秒检测宿主出口、TUN DoH、IPv6 探针及管理回程，连续 3 次失败记录告警；默认不改变出口，native 回退需显式开启。
- 运行中但不自启的升级确认后，重启由 watchdog 或首次离线配置操作核对旧启动周期、实际服务与 TUN/防护残留，再清除旧 Active 和健康告警；同一启动周期的代理故障仍按原健康策略处理。
- Telegram 原生 IPv4 控制连接；标记直连，数字 DNS 上游 `1.1.1.1:53` 同样标记，绕过本地 DNS stub 与环境代理。

**这仍是候选版。** 已完成单元/故障注入测试、安装流程模拟、静态构建和 sing-box 1.12.12 配置加载检查。尚未在真实 Debian / Alpine VPS 验证 TUN、nftables、服务监督、SSH IPv4/IPv6 和断链回滚。不能将这些检查解释成“不会掉 SSH”或“绝不泄漏 IP”。

## 与 v1.0.0 的兼容变化

1. 关闭 `auto_redirect`，保留 `auto_route` 与 system TUN stack；减少 nft 透明重定向覆盖 SSH 策略的风险。Docker / 转发场景需重新验收。
2. 原 TCP/53 代理 DNS 改为 HTTPS/443，适配限制 CONNECT 端口的 HTTP 代理。
3. 回滚由独立服务管理；不再依赖 Telegram 或 SSH 启动的游离子进程。
4. IPv6 普通公网流量阻断，放行必要 ICMPv6（含 ND / MLD）、DHCPv6、SSH 和明确管理 IP；移除整个 ULA / 链路本地网段的宽泛放行。
5. 升级保留既有自启状态；原先正在运行的代理升级后重新验证并开启 180 秒确认窗口，需要新 SSH 连接执行 `lcg confirm`。超时会安全停用并关闭自启。
6. 故障清理不再吞掉错误；增加 `lcg recover`。Telegram 更新在执行前持久化领取，避免重启重复执行。

## 安装前

- root；先准备 VPS 提供商的 VNC / Serial Console，保留两个 SSH 窗口。
- 内核允许 `/dev/net/tun`、nftables、策略路由、SO_MARK。受限 LXC / 容器可能无法使用。
- sing-box **1.12.0 或以上的 1.x**，构建必须包含 `with_clash_api`；安装器通过真实 `sing-box check` 检验 TUN、DoH、selector 与 Clash API 配置。已验证的核心版本为 1.12.12，其他版本需要再次验收。
- 节点必须是稳定 IPv4 数字地址；不接受代理服务器域名。代理需允许 HTTPS/443，并支持 IPify 检测目标与 Cloudflare DoH。
- 使用稳定出口 IP；每次请求不同出口 IP 的代理可能因“预检与宿主出口不一致”被拒绝。
- 节点只能使用单播 IPv4，拒绝本地回环/多播、TUN 网段 172.19.77.0/30 和控制 DNS 地址 1.1.1.1。不要叠加其他 TUN / VPN。程序拒绝占用的 TUN 接口 lcg-tun、表 2022、规则 9000~9049，以及保护规则优先级 50、100~139（无论当前端口数量）与 `inet lcg_go_ipv6` 表；不会清空其他防火墙。
- 管理客户端填写单个 IPv4 /32 或 IPv6 /128，配置时拒绝回环、链路本地、多播和未指定地址；普通私网 IPv4 与 IPv6 ULA 仍可使用。多网卡或策略路由必须通过实际带标记回程核对；不兼容时会拒绝启用。
- Alpine 开启同一稳定版的 community 仓库，不要混用 Edge。

## 安装 / 升级

```sh
unzip lcg-go-debian-alpine-v1.1.0-rc7-complete.zip
# 或使用 tar.gz，二者包含同一套文件：
# tar -xzf lcg-go-debian-alpine-v1.1.0-rc7-complete.tar.gz
cd lcg-go-single
sh install.sh
lcg doctor
lcg
```

安装器校验解压目录内 SHA256 清单，安装系统依赖，从官方 APT 仓库 / Alpine community 安装 sing-box；检查 TUN 和核心能力。ZIP 的可执行位丢失时会自动修正。外部 `LCG-rc7-archives-SHA256SUMS.txt` 校验两个下载包：`sha256sum -c LCG-rc7-archives-SHA256SUMS.txt`。

首次安装只启动独立回滚服务，不自动启用代理。`lcg init` 首次从 `SSH_CONNECTION` 记录管理 IP 和 SSH 端口；升级不会覆盖节点、凭据与 SSH 设置。若 sudo 清除了 SSH_CONNECTION、或从控制台安装，必须显式执行 `lcg protect PORT CLIENT_IP` 保存管理目标。

升级先备份到 `/var/backups/lcg-go/时间-进程号/`，记录代理、Bot 与 watchdog 的运行/自启状态。失败时先校验网络清理，再恢复原管理程序、配置、服务文件和服务状态；若清理失败，保留当前恢复记录与备份，要求从控制台修复。旧代理停止并完成恢复后才进行软件源/依赖网络操作，操作失败会进入已有回滚流程。系统依赖包及软件源变更不做自动降级。

存在待确认启动 / 未完成事务时拒绝覆盖安装，先处理 `confirm`、`disable` 或 `recover`。

## 首次启用

**开启自启前必须有持久管理 IP（IPv4 /32 或 IPv6 /128）**，不能只依赖当前 SSH 会话。固定目标使用可路由的管理地址；现有 CIDR 格式不能保存链路本地 IPv6 的接口 zone。实时 SSH 元组中的 IPv4/IPv6 %接口信息会保存在快照中，首次探测与带标记复验均使用相应 oif；这不代表已完成真实 VRF 环境验收。没有固定目标时，普通 enable 和开启自启的升级会在启动前拒绝，确认也不能绕过；原自启关闭的升级保持原策略。

```sh
lcg protect 2222 你的管理客户端公网IP    # 改成真实 SSH 端口与客户端 IP
lcg                                   # 添加 SOCKS5 / HTTP 节点
lcg nodes
lcg test 节点ID
lcg enable                            # 自动验证；开始180秒确认窗口
```

在本地电脑另开一个新的 SSH 连接：

```sh
ssh -p 2222 root@你的VPS原公网IP
```

在新的 VPS 会话里检查并确认：

```sh
lcg status
curl --noproxy '*' -4 --max-time 12 https://api4.ipify.org
ip -4 rule show
ip -6 rule show
nft list table inet lcg_go_ipv6
lcg confirm
```

人工验收新 SSH 成功仍是必要步骤；自动路由检查不能代替真正握手。普通 `enable` 和运行中升级在确认前均保持实际自启关闭；只有 `confirm` 验证通过后才应用目标策略。普通 `enable` 的 `confirm` 开启自启；安装器对运行中的升级使用 `upgrade-enable yes|no`，确认时保留升级前自启策略。确认前重新验证节点、配置、Active 状态、宿主出口与管理回程；中断的切换、旧版无类型或未就绪事务必须 `recover`，不能确认。任何验证失败保留恢复记录。未确认事务超时或恢复失败时，独立 watchdog 会停用代理、关闭自启、清理规则、还原事务文件；网络检查失败保留记录重试。确认后的持续故障处理使用下述健康策略。

**确认限制：`lcg confirm` 不检查 SSH 会话是否新建。原 SSH 尚可使用不能证明能重新登录。** CLI 和菜单确认前均输出警告；必须由管理员另建 SSH 连接、完成登录后在该连接中确认。确认会取消 180 秒回滚，保留带外救援控制台。当前版本提供人工验收流程，没有程序级新会话保证。

**重启状态协调：** `BootEnabled=false` 的已确认运行状态会记录启用时的 boot ID；兼容 rc3 的旧网络快照。新启动周期内，服务确实已停止、实际自启仍关闭、无待处理事务/防护日志、无 `lcg-tun` 和项目保留规则时，watchdog 或首个离线编辑操作才保存 Active=false 并清除旧健康告警。未知服务状态、残留防护、自启策略冲突或缺少启动周期证据不会自动协调，先 `lcg recover`。协调仅更新状态，不替代原生出口/DNS恢复验收，也不自动更改网络或自启设置。

## 命令

| 命令 | 作用 |
|---|---|
| `lcg` | SSH 数字菜单 |
| `lcg doctor` | 核心版本 / 构建标签 / 配置能力检查，不启动 TUN |
| `lcg status` / `lcg nodes` | 查看真实运行状态 / 节点 |
| `lcg test ID` | 通过指定代理独立获取 IPv4 出口 |
| `lcg enable` | 预检、临时启动、验证、等待确认 |
| `lcg confirm` | 在新 SSH 会话中确认；重验节点、配置、状态、出口、管理回程，普通启用开启自启，升级保留原策略；重复确认仍重新验证 |
| `lcg switch ID` | 预生成验证配置，切换并复核出口，提交状态；异常恢复旧选择与文件 |
| `lcg disable` | 校验服务停止、关闭自启、清理规则，保存停用状态 |
| `lcg recover` | 恢复未完成离线事务；网络故障则校验停用与原生恢复，可重试 |
| `lcg repair` | 已确认停机且无事务时重新生成并检查配置 |
| `lcg add ID socks5\|http IPv4 PORT [USER]` | 添加节点；有 USER 时无回显读密码，拒绝 PASS 参数 |
| `lcg health-policy alert` | 默认连续故障只写日志和状态告警 |
| `lcg health-policy native` | 明确允许连续故障后停用代理，检查恢复并使用原生出口 |
| `lcg protect PORT [CLIENT_IP/none]` | 设置 SSH 保护；需先停用。省略 IP 保持原值，none 显式清空；清空后不能开启自启 |
| `lcg remove ID` | 删除节点；需先停用代理 |

待确认启用期间不允许开始另一个切换事务。在线切换遇到进程崩溃或恢复失败时，独立回滚会选择停止代理并还原持久化状态；不会冒险自动重启网络。

“已提交，但恢复记录清理待重试”表示运行选择与配置、状态已提交，后续只清理日志；不会将已提交操作误当作失败回滚。

## 持续健康与恢复核验

默认 `alert`：约 30 秒一次（探测耗时会延长间隔），连续 3 次失败后写入服务错误日志和 `health.json`；`lcg status` 展示最后成功出口、失败次数及策略。健康告警不主动发送 Telegram 消息。成功检查重置计数，换节点或出口基线后重新计数。

```sh
lcg health-policy alert                 # 默认，只告警
lcg health-policy native                # 显式允许普通 IPv4 回到原生 VPS IP
```

`native` 连续失败后停用代理并关闭自启；原生出口 / DNS / 管理回程或残留检查失败时，保留 recovery 类型告警并持续重试。旧的已提交事务日志不会清掉这类新恢复任务。没有自动尝试其他代理节点，也没有 IPv4 kill switch。

启用前记录原生 IP、规则/路由/nft 及 SSH 元组；停止后只读比较，统一检查接口 `lcg-tun`、表 2022、规则 9000~9049、管理保护优先级 50、整个 SSH 保护优先级 100~139 和 `inet lcg_go_ipv6` 表。启用前、恢复成功判定、重启状态协调、离线编辑/修复/事务恢复共用这一只读检查；查询失败同样拒绝操作。缺失 guard 记录或缩减过 SSH 端口列表，也不会跳过历史保留优先级。只有已记录且完整归属匹配的防护规则可删除；不会覆盖整个快照或删除归属不明的核心残留。其他软件使用非保留资源的改动写入差异；占用保留资源则拒绝操作且不猜测所有权、不删除规则；若管理回程改变或网络探测失败则保留恢复任务，需要控制台诊断。完整恢复成功且 Active=false 已保存后，消费的快照才被清理。启用时同步失败也会在停网验证及旧文件恢复成功后清理快照；快照删除失败仍保留告警与事务以便重试。已干净停用、无事务/防护记录且只读网络检查通过时，重复 disable/recover 不新建告警，也不依赖旧快照或外部 IP 查询。恢复告警或已就绪未确认事务会阻止重新启动，保护原快照。没有快照但有实际恢复任务时仍验证原生 IPv4 / DNS，但不能证明回到未记录的原路径；跨重启不精确比较过期管理路径 / 原 IP。

原生检测使用系统解析器和新 curl 请求访问 IPify；其可达性是启用 / 成功恢复的条件。外部探测服务故障也会使恢复记录保留，不会据此重写第三方规则。新 SSH 握手仍由管理员在另一客户端完成。

## Telegram

在菜单 9 输入 BotFather Token 与自己的数字 User ID。只接受指定用户的私聊，拒绝群聊与其他用户。

支持 `/start`、`/help`、`/status`、`/nodes`（节点按钮）、`/enable`、`/disable`。`/confirm` 只返回新 SSH 确认提示，不提交事务或清除回滚记录；Telegram 在线不能证明 VPS 的新 SSH 连接可用。

- Token 和代理密码使用无回显输入；无法关闭回显时拒绝读取。退出或中断时恢复原终端设置。
- API 错误统一脱敏；凭据文件 0600、配置目录 0700。凭据仍为明文存储，不是加密保险箱。
- Telegram DNS 与 HTTPS 控制套接字使用原生路由标记，普通 IPv6 控制连接关闭。VPS 原生网络必须能够访问 `1.1.1.1:53` 与 `api.telegram.org:443`。
- 更新 ID 在执行之前原子持久化、串行领取，避免重复执行。若领取后崩溃，该指令可能未执行；检查状态后发送新指令。不是严格的 exactly-once 执行。
- 不要只靠 Bot 恢复。保留 SSH、本地控制和提供商控制台。

不要把 Token / 密码放进 shell 历史或进程参数；优先使用交互菜单，不对公网暴露 API 19090。

## 服务与恢复文件

Debian：

```sh
systemctl status lcg-go lcg-go-bot lcg-go-watchdog.service
journalctl -u lcg-go-watchdog.service -n 80 --no-pager
journalctl -u lcg-go -n 80 --no-pager
```

Alpine：

```sh
rc-service lcg-go status
rc-service lcg-go-bot status
rc-service lcg-go-watchdog status
tail -n 80 /var/log/lcg-go-watchdog-error.log
```

`/etc/lcg-go/`：

| 文件 | 内容 |
|---|---|
| `state.json` | 节点、凭据、选中出口、SSH 设置 |
| `sing-box.json` / `api-secret` | 核心配置 / API 秘密 |
| `telegram.json` / `telegram-progress.json` | Token、用户 / Bot 指纹和更新偏移 |
| `rollback.json` | boot ID、uptime 截止、待确认记录 |
| `transaction.json` | 旧状态、旧配置、提交标记，用于崩溃恢复 |
| `guard.json` | 已记录的路由规则、nft 所有权标记；清理失败不删除 |
| `network-before.json` | 启用前网络快照、原生 IP 与 SSH 回程路径 |
| `recovery-check.json` | 停止后的只读差异、残留 / 回程异常及原生探测结果 |
| `health.json` | 检查时间、最后成功出口、连续失败与告警 |

恢复时核对每条规则的完整端口 / 标记 / 表归属；发现同优先级外来规则时拒绝删除并反馈。不要手工删除恢复记录，也不要使用 `nft flush ruleset`。

## 明确的边界

- 主要代理宿主 IPv4 TCP；捕获的非 DNS UDP 拒绝。HTTP CONNECT 不是完整 UDP VPN。
- 私有网段、SSH、管理 IP、节点服务器与控制平面是明确直连例外；本地 DNS stub / 原有私有 DNS 仍可能直连。DoH检查验证 TUN 内解析，**不宣称整台宿主的所有 DNS 都无泄漏**。
- IPv6 不提供代理出口；保留网络维护与管理例外。IPv6失败探针只是辅助检查，不能独立证明所有程序均无泄漏。
- 没有完整 IPv4 kill switch；核心崩溃、尚未启动、重启恢复过程中，普通 IPv4 可能恢复原生直连。
- 不支持自动故障切换到另一个代理节点；失败时还原或停用。Docker / CNI、复杂多公网IP与多网卡仍需独立验收。
- 记录的管理 IP 与现有 SSH 会话受保护；新的未知管理来源必须另做验证。

## 开发验证 / 构建

```sh
sudo env PATH="$PATH" go test -race ./...  # 包含真实 root 门槛的管理 CLI 单元场景
go vet ./...
sudo env PATH="$PATH" LCG_REQUIRE_CORE=1 LCG_TEST_SING_BOX=/path/to/sing-box go test -v ./...
# 真实 VM 能力验收，禁止 SO_MARK 缺失时跳过：
LCG_REQUIRE_INTEGRATION=1 LCG_TEST_SING_BOX=/path/to/sing-box go test -race -v ./...
python3 -m unittest -v tests/test_install.py  # 13个方法/36次安装模拟（含前置退出反例），不操作真实系统
sh -n install.sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o dist/lcg-linux-amd64 main.go
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o dist/lcg-linux-arm64 main.go
```

Go 1.23+；只有标准库。测试和安装模拟不需要在 VPS 安装 Go / Python。新源码构建后必须重新生成 `SHA256SUMS`。

CI 的 Go 管理 CLI 测试显式以 root 执行；Python 安装模拟通过私有 id 替身覆盖权限分支，不需要以 root 运行 Python。CI 已提供真实核心校验必填入口，以及人工选择的 Debian / Alpine 自托管 VM job。`tests/vm_acceptance.sh` 是明确 opt-in 的服务失败重试 / 进程复活验收；完整网络矩阵见 `tests/VM-ACCEPTANCE.md`。这些入口本次未在真实 VM 执行，不能作为已有验收结果。

## 实机验收清单（本次尚未执行）

- Debian 和 Alpine 各测试首次安装、升级、重启；包含原运行/自启组合及失败还原。
- IPv4 / IPv6 保持原 SSH，并以原 VPS 地址建立新的 SSH。
- 新节点配置错误、CONNECT 拒绝、超时、进程崩溃、磁盘写失败，核对运行选择与持久化恢复。
- 180 秒内停止 / 重启 Bot；独立回滚继续运行。代理断链后回滚成功、没有错误残留规则。
- 重复 disable / recover；故意注入清理失败，记录保留且重试能恢复。
- IPv6 ND / MLD / DHCPv6 保持正常，普通 IPv6 公网被阻断。
- SOCKS5 与只允许 CONNECT/443 的 HTTP 节点下，宿主出口和 DoH 正常。
- 原生控制 DNS 与 Telegram 在代理失效时可用；Token 未出现在输入回显和错误日志。

上游文档：https://sing-box.sagernet.org/configuration/inbound/tun/ 、https://sing-box.sagernet.org/configuration/dns/server/https/ 、https://sing-box.sagernet.org/configuration/experimental/clash-api/

OpenRC 监督参考：[官方监督指南](https://github.com/OpenRC/openrc/blob/master/supervise-daemon-guide.md)。
