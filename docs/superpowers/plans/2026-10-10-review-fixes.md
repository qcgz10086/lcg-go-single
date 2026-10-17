# LCG v1.1.0-rc1 审查修复实施计划

依据：用户上传的 v1.0.0 审查结论；执行方式：本会话直接修改、验证并交付。

约束：保留 main.go 单文件、Go 标准库、静态 amd64/arm64 二进制、Debian systemd / Alpine OpenRC。

1. 网络与恢复：修改 main.go 的 guardUp/guardDown；保存原始路由、实际 SSH 对端与本地源地址；独立 fwmark 控制流量；关闭会覆盖管理策略的 auto_redirect，保留 auto_route；IPv6 仅放行控制协议、SSH和明确管理地址。逐条核对清理，失败保留元数据。测试覆盖缺失规则、删除失败、规则冲突。
2. 事务：启用前预检节点和配置，arm 后才启动；验证选择、宿主 IPv4、DNS、IPv6 阻断和管理路由；失败完整停止恢复。切换前写恢复日志，配置先检查；失败恢复旧选择、旧文件并复核；进程崩溃由独立 watchdog 停用后恢复日志。测试配置检查失败、API失败、host验证失败、state写失败、恢复失败。
3. 生命周期与安全：独立 systemd timer 或 OpenRC supervise-daemon watchdog；持久倒计时、确认/停用幂等。Telegram SO_MARK 原生路由、禁环境代理、脱敏、无回显输入、执行前持久化 update_id（至多一次执行，崩溃可能遗漏，由用户重新下命令）。测试过期/未过期/不同boot alarm、去重与敏感错误。
4. 安装：校验包内 SHA256，升级备份并保留服务运行/自启状态，失败恢复旧文件；验证 sing-box >=1.12.0 及实际 TUN/selector/Clash API/DoH 配置；生成独立 watchdog 服务。测试 shell 语法、安装器命令模拟。
5. 交付：go test/race/vet、目标版本 sing-box check、交叉编译、SHA256/ZIP完整性；更新 README；单独提供修复说明与明确未做实机测试的验收清单。

Review Focus：多网卡原生策略路由、IPv6-only管理、OpenRC真实监督重启、目标系统断链、公网出口会随请求变化的代理。前两者自动复核不匹配时拒绝启用；其余注明仍需目标VPS验收。
