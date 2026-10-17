# LCG v1.1.0-rc2 第二轮审查修复计划

依据：用户提供的 rc1 第二轮审查，包 SHA256 298b65c68f36575177d18176d6ffb278bff4cfcbeb0ed086f52ff03b9e3a463b。

约束：单文件 Go 标准库，静态 amd64/arm64；默认健康故障只告警，native 回退需要明确设置；不宣称完成生产验收。

1. 故障回归：离线 state 写失败、最后节点删除失败、离线崩溃窗口、无待确认任务的状态不一致、密码参数拒绝。
2. 恢复核验：只读快照差异、TUN/2022/9000-9049 残留、原管理回程与原生IPv4/DNS；失败留下 alarm/journal 与 recovery-check.json；第三方规则不重写。
3. 监督：Debian 常驻 Restart=always watchdog，失败继续轮询，无启动速率封锁；迁移并在失败升级时恢复旧timer状态；Alpine 保留独立 supervise-daemon。
4. 健康：确认后30秒检测、3次失败记录与告警；native 明确开启后走已验证停止恢复，失败继续重试。持久最后成功出口和错误。
5. 验收入口：真实核心 CI 必填，VM 严格模式禁用 SO_MARK skip；实际服务失败重试/复活脚本与完整双系统人工矩阵；本环境不具备真实VM。
6. 独立复核，处理重要问题；测试/race/vet/core/installer/unit syntax，静态交叉编译、清单、ZIP；保存交付 rc2 与逐项修复说明。
