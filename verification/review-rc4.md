# rc4 独立只读源码复核记录

复核范围：rc4 与 rc3 源码差异，重启状态协调、确认警告、回归测试；未改动内核规则或项目文件。

结论：一个 Important、一个 Minor；未发现 Critical。

* Important：reconcileBootState 原先只使用 reservedNetworkLine，漏掉 guardUp 安装的 pref 50/controlMark 与 pref 100+/SSH source-port 规则。若这些规则仍在而 guard 日志已无，状态会错误协调为 inactive。需同时检查 IPv4/IPv6，兼容 ip -N 的 lookup 254。
* Minor：README 说“配置冲突”阻止协调，而代码实际检查自启策略冲突。

聚焦 race 运行：9 个顶层测试、23 个子用例，package 1.166 秒，通过。未发现新的锁递归或配置事务冲突。确认警告满足审查要求的诚实限制说明。

实现者随后添加四个故障用例，观察失败后修正保留优先级检查，并改正文案；完整套件为 60 PASS、1 SKIP。后续修正未再进行第二次独立复核。

未验收：真实重启、SSH 新连接、TUN/nft/SO_MARK、systemd/OpenRC 实际监督、ARM 执行、最终归档完整性或最终安装模拟运行。这些由单独的验证记录说明。
