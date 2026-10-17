# LCG Go Single v1.1.0-rc6 修复记录

修订依据：用户提供的《LCG Go Single v1.1.0-rc5 — 第七轮专项代码审查报告》。两次上传的报告内容一致，原文保存在 `verification/review-rc6-input.md`；rc5 修复记录保存在 `verification/rc5/CHANGELOG-REVIEW.md`。本版处理 4 项 P1、4 项 P2 和 6 项 P3，增加 19 个 Go 顶层回归测试。版本仍为候选版。

## 审查问题与修改

| 编号 | 修改后的行为 | 主要验证 |
|---|---|---|
| P1-01 | 运行中升级先记录原自启目标，再关闭实际自启；管理程序也在启动前关闭自启。待确认期间保持关闭，确认成功才应用目标。Ready、超时和恢复事务阻止重新启动。 | 两种目标策略的启用/确认；Debian/Alpine 活跃升级；启动门禁 |
| P1-02 | IPv4-mapped IPv6 归一化为 IPv4；支持 ss 带/不带状态列。IPv6 使用 IPv6 查询，实时元组保留 zone，路由探测使用对应 oif；地址族及作用域冲突拒绝。 | IPv4、mapped、IPv6、zone 的路由参数与快照断言 |
| P1-03 | 采用报告方案 A：目标自启开启时，启用前必须有持久管理主机 IP，确认时再次检查。不能仅凭在线 SSH 会话开启自启。目标自启关闭的升级保留原策略。 | 缺少客户端在探测/事务前拒绝；确认不能绕过；README 指引 |
| P1-04 | 安装测试私有 PATH 模拟 id -u，正常场景返回 0；保留生产 root 检查。失败测试必须命中注入点、发生回滚并核对文件及服务，不能将前置退出算作回滚。 | 33 次模拟 root 安装及 3 次假 UID 1235 反例；13 方法全部通过 |
| P2-01 | IPv4 TUN 排除列表只加入 IPv4 客户端；IPv6 继续进入 nft 白名单和管理回程检查。静态客户端仅允许 /32、/128，拒绝未指定地址。 | 混合地址族配置、nft、探针及前缀测试；真实核心加载 IPv6 管理配置 |
| P2-02 | guard-up 在设备访问/快照捕获前执行门禁，startupConfig 再检查。恢复告警、Ready、过期及无告警的未提交事务拒绝，保护原快照。 | 状态矩阵与快照保留；仅首次有效且未 Ready 的启用事务获准 |
| P2-03 | 成功恢复先保存 Active=false，再消费快照和恢复记录；写入失败保留证据。已干净停机且无待处理记录时，重复 disable/recover 经只读检查后结束，不探测 IPify 或创建告警。 | watchdog/disable 成功及保存失败；过期快照/探测故障；损坏状态恢复 |
| P2-04 | 菜单传播 EOF/输入错误，半表单不操作；匿名节点跳过密码；菜单节点测试复用 probeNode，缺失节点明确报错。 | 带超时的 EOF、半表单、匿名添加、缺失节点及共享探测 |
| P3-01 | Alpine 优先识别 /etc/alpine-release，兼容 os-release 裸值、单引号、双引号 ID。 | marker、引号、非 Alpine；原 rc5 逻辑失败复现 |
| P3-02 | 自有规则接受 lookup main/254，仍核对标记、端口等完整归属。 | main/254 接受、其他表拒绝 |
| P3-03 | 删除选中节点同步清空 LastExitIP，防止沿用旧出口证据。 | 回退选中及删除最后节点 |
| P3-04 | protect PORT none 显式清空固定客户端；省略或留空保持原值，更新 CLI/菜单提示。 | none 清空、空值保留、配置事务 |
| P3-05 | 节点要求单播 IPv4，排除回环、多播、未指定地址、172.19.77.0/30 和控制 DNS 1.1.1.1。 | 特殊地址拒绝；普通私网/公网接受 |
| P3-06 | 安装脚本版本更新为 rc6；升级先停止并恢复旧代理，再操作依赖/软件源，失败进入现有回滚。 | Debian/Alpine 顺序及 apt/密钥/apk 故障；首次缺依赖 |

## 独立复核与追加修复

运行逻辑和安装器分别独立审查。运行复核发现新快捷路径曾在 state.json 损坏时过早返回，导致显式 recover 未先停服务。现改为读取失败只取消快捷路径，继续关闭服务、自启和防护；有有效事务时恢复旧状态，无事务时保留损坏状态、快照和告警并返回错误。两个回归场景先失败后通过。

安装复核发现旧 timer/service 的字节基线创建过早，未覆盖随后写入的旧服务文件。已移至准备完成后；删除旧 service 或破坏旧 timer 的反向变异均被断言拒绝。修复后独立定向复测通过，复核范围内未报告剩余严重或重要问题。详情见 `verification/review-rc6.md`。

现有静态管理 CIDR 不保存 IPv6 接口 zone。固定自启管理目标应使用可路由地址；仅有链路本地 IPv6 时，本版不构成完整的开机管理路径方案。实时 SSH 元组已保留 zone 并测试，但没有真实接口路由验收。

## 最终验证（2026-10-15）

| 检查 | 结果 | 证据 |
|---|---|---|
| 完整 Go race，真实核心必填 | 85 个顶层通过、1 个 SO_MARK 权限跳过、0 失败；10.789 秒 | verification/go-test-rc6.json、go-test-rc6.txt |
| Python 安装器完整测试 | 13 个方法、36 次安装执行通过；另有 4 次 stub confirm；36.046 秒 | verification/install-test-rc6.txt、rc6-install-summary.md |
| 真实核心配置 | sing-box 1.12.12；包含新增 IPv6 管理配置加载，均通过 | 完整 Go 日志中的真实核心用例 |
| Go 静态检查、格式 | go vet、gofmt 检查通过 | verification/static-checks-rc6.json |
| 脚本/Python/CI 静态检查 | sh -n、py_compile、YAML 解析及各 run 步骤 bash -n 通过 | 同上 |
| systemd 定义静态验证 | 三个生成单元通过 systemd-analyze verify；仅替换临时验证路径 | verification/systemd-units-rc6.txt |
| 静态构建 | Linux amd64、arm64 成功；amd64 version 为 v1.1.0-rc6 | dist/、静态检查记录 |
| 独立复核 | 运行与安装分别复核；追加修复后的定向复测通过 | verification/review-rc6.md |

测试命令：

```sh
LCG_REQUIRE_CORE=1 LCG_TEST_SING_BOX=/path/to/sing-box go test -race -count=1 -json ./...
python3 -m unittest -v tests/test_install.py
```

Go 管理 CLI 测试含生产 root 门槛，本次实际 UID 为 0；CI 配置改为显式 sudo 执行 Go CLI 测试。Python 使用私有 id、包管理、网络和服务替身，不操作宿主系统。容器仅映射 UID 0，切换真实非 root 返回 EINVAL，因此不能声称已验证真实非 root 进程；3 个假 UID 反例仅证明前置权限退出不会误判为回滚。

## 完整性交付与验收边界

ZIP/TAR.GZ 从同一冻结目录生成，先写临时文件，归档关闭并 fsync 后才替换最终文件；检查 ZIP 中央目录、EOCD、CRC、独立 unzip、gzip 读至结尾、两种归档全部成员字节和 SHA256SUMS。保存后重新下载的实际核验、精确大小及摘要记录于单独交付的《修复与完整性说明》。目录内旧日志有版本标识，本轮以 rc6 证据为准。

本次未执行真实 TUN/nftables/SO_MARK、systemd/OpenRC 服务运行、IPv4/IPv6 新 SSH、实际重启、180 秒实时时间窗、真实非 root CI 或 ARM64 硬件验收。远程 CI 未执行。包管理及软件源变更不在安装器托管文件回滚范围，失败不自动降级系统包。真实 VM 矩阵与入口已更新至 rc6，见 tests/VM-ACCEPTANCE.md 与 tests/vm_acceptance.sh。
