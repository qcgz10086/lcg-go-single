# LCG Go Single v1.1.0-rc4 第四轮审查修复说明

日期：2026-10-10。依据用户提供的 rc3 第四轮独立代码审查报告。
审查基线 tar.gz SHA256：`904c906a4f7432aba49f8c798ab5a6364dc1065835ad53be9900005a2491d467`。
该报告已确认 rc3 归档完整；本轮修正运行状态与确认提示，继续验证最终交付归档。

## 审查项处理

| 审查项 | rc4 修改 | 验证与限制 |
|---|---|---|
| P1：confirm 无法证明调用来自新 SSH | CLI 和菜单在确认前明确警告：旧连接可用不能证明可重新登录，确认取消 180 秒回滚；安装器和 README 同步说明，要求人工另建 SSH 并保留救援控制台 | 警告内容回归通过。采用报告允许的明确警告方案，没有实现会话来源认证，仍需人工验收新连接 |
| P2：运行中且禁自启升级，确认后重启留下 Active=true | 启用时记录 active_boot_id。在新启动周期，保存策略与实际自启均关闭、API 不运行、服务已停止、无事务/防护日志、无 TUN 或项目保留网络资源时，watchdog 或首个离线编辑协调 Active=false，并重置旧健康记录 | Debian/Alpine 模拟的 upgrade-enable no→confirm→reboot→watchdog/离线编辑通过；节点与凭据保留。兼容 rc3 的旧网络快照；缺少启动周期证据不自动协调 |
| 自动协调可能掩盖同启动周期故障 | 当前 boot ID 或当前启动周期快照阻止自动协调；未知服务/网络查询、实际自启冲突、残留规则、alarm/journal/guard 均拒绝协调 | 同周期健康告警保留；不确定条件下仍保持 Active，离线修改拒绝；状态写失败可重试 |
| 审查环境的安装测试超时 | 在这里执行报告中的完整命令 `python3 -m unittest -v tests/test_install.py`，保存实际输出 | rc3 基线 9.220 秒完成；rc4 7 个方法、19 组模拟组合在 9.046 秒完成。未复现报告环境的超时，不宣称修正了已证明的安装器故障 |

状态协调只写状态和健康文件，不启动服务、不改自启、不删除网络规则，也不代替原生出口/DNS恢复验收。保留原有健康策略与确认事务检查。

## 独立源码复核及后续修正

修复后安排一次独立只读复核。发现一个 Important：只检查 TUN 相关规则会漏掉无 guard 日志时仍存在的管理标记和 SSH 回程保护规则。新增 IPv4/IPv6、`lookup main`/数字 `lookup 254` 四个故障用例，先观察错误地清除 Active 的失败，再补充保留优先级 50 和已配置 SSH 端口对应的 100+ 优先级检查。保留优先级被占用时一律拒绝协调，不猜测归属、不删除规则。完整 race 套件验证后续修正。

复核另指出 README 将“自启策略冲突”误写为“配置冲突”，已改正。独立复核当时的聚焦 race 运行为 9 个顶层测试、23 个子用例，通过；后续修正没有安排第二次独立源码复核。复核未替代真实 VM 或归档验收。

## 已执行验证

| 验证 | 实际结果 | 范围 |
|---|---|---|
| Go race 完整套件 | 61 个顶层测试：60 PASS、1 SKIP、0 FAIL；package 2.545 秒 | 使用 `-race -count=1`；跳过 TestMarkedControlResolverAvoidsSystemStub，因为本环境 SO_MARK 无权限 |
| sing-box | 真实 1.12.12，`LCG_REQUIRE_CORE=1` 配置检查通过 | 不证明真实 TUN 流量 |
| 安装模拟 | 7 个方法、19 组 Debian/Alpine 模拟组合通过，9.046 秒 | 私有 fake root；管理器及服务 stub，非真实 init 系统 |
| 静态检查 | go vet、两个 shell 语法、CI YAML、3 个 systemd 单元 verify 通过 | 没有启动真实 systemd/OpenRC 或运行远程 CI |
| 构建 | Go 1.27.2，amd64/arm64 静态 ELF；amd64 version 输出 rc4 | arm64 未在硬件执行 |

证据：verification/go-test-rc4.json、go-test-rc4.txt、install-test-rc4.txt、environment-rc4.json、systemd-units-rc4.txt、review-rc4.md。rc4-red.txt 与 review-rc4-red.txt 保存修正前失败；rc1/rc2/rc3 为历史记录。

## 包完整性与安装

ZIP 和 tar.gz 先写 .part，关闭归档并 flush/fsync，再原子改名。包内 SHA256SUMS 覆盖源码、二进制、脚本、文档与验证记录。外部校验文件核对两个完整安装包。保存后的重新下载、字节核对、中央目录/CRC、gzip/tar 与逐文件 SHA256 结果写入外部交付说明。

```sh
sha256sum -c LCG-rc4-archives-SHA256SUMS.txt
unzip lcg-go-debian-alpine-v1.1.0-rc4-complete.zip
# 或：tar -xzf lcg-go-debian-alpine-v1.1.0-rc4-complete.tar.gz
cd lcg-go-single
sh install.sh
lcg doctor
lcg
```

启用或运行中升级后，在 180 秒内另建 SSH、登录成功后执行 `lcg confirm`。该命令不能证明会话新旧。不要手动删除恢复记录。

## 待执行的真实验收

仍为候选版。没有真实 Debian/Alpine 重启、新 SSH IPv4/IPv6、TUN/nft/SO_MARK、真实 180 秒恢复、代理断链控制平面或 ARM 硬件结果。tests/VM-ACCEPTANCE.md 已补充禁自启升级后确认与重启的两阶段人工验收；入口文档和 opt-in 脚本不能当作已通过。

产品范围仍为宿主 IPv4 TCP 代理及既有管理/私网/控制平面直连例外、普通 UDP 限制。没有完整 IPv4 kill switch 或自动换节点，不宣称不会断 SSH 或全机 DNS/IP 不泄漏。
