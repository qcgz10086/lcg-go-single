# LCG Go Single v1.1.0-rc7 修复记录

依据：用户提供的《LCG Go Single v1.1.0-rc6 — 第八轮专项代码审查报告》，原文保存在 verification/review-rc7-input.md。报告确认 rc6 已闭合前轮全部 14 项问题，未发现新增 P0/P1/P2；本版仅补齐报告的 3 项低优先级边界观察，不据此宣布正式版。

基线 rc6 TAR.GZ 为 6,071,975 字节，SHA256：fb540e9f5f2292bddfe6805d23cb88f7ef4cab3673bf398db20f265fdac1386e，与本轮审查指纹一致。rc6 原修复记录保存在 verification/rc6/CHANGELOG-REVIEW.md。

## 三项修改

| 报告项 | 实现 | 回归证据 |
|---|---|---|
| P3-A 固定管理地址校验 | validateState 在配置阶段要求单播主机 IPv4 /32 或 IPv6 /128，拒绝回环、链路本地、多播、未指定地址及有限广播；先 Unmap 再校验，防止 mapped 回环绕过。普通私网 IPv4 与 IPv6 ULA 仍可使用，不强制公网。protect 失败不改变状态、配置或创建事务。 | TestFixedManagementTargetsRejectUnroutableHosts；TestProtectRejectsUnroutableTargetWithoutChangingFiles |
| P3-B 同步启用失败快照清理 | enableWithPolicy 的 fail 路径在 stopNetwork 和 restoreFiles 都成功后删除快照，再执行原有结束清理。停网/恢复验证、旧文件恢复或快照删除失败，均返回错误并保留恢复证据；快照删除失败不清告警或事务。 | enable/upgrade 两条成功回退；网络验证、文件恢复、快照删除三条失败注入 |
| P3-C IPv4 套接字接口信息 | 在 netip.ParseAddr 前拆分地址与 %接口，分别保留 IP 地址族和接口；mapped IPv4 归一化后也保留接口。快照继续使用原 Peer/Source 字段，无新增字段；首次探测和从持久快照读取的带标记复验均使用相应 oif。拒绝空、重复或冲突的作用域及不同地址族。 | 本地端/对端/两端接口、mapped 接口、带标记复验、错误元组；既有 IPv6 与 zone 测试通过 |

固定链路本地管理地址现会在 protect 阶段被拒绝。实时捕获的 IPv6 链路本地 SSH 元组仍可携带 zone 检查；这不等于支持无 zone 的静态链路本地自启目标。IPv4 %接口的解析支持也不等于完成真实 VRF 策略和端到端管理路径验收。

## 实际验证（2026-10-15）

新增 rc7_review_test.go 的 6 个顶层回归组。修复前 5 个相关组出现预期行为失败，另一个非法元组保护组原已通过；没有用编译失败充当行为复现。红/绿记录为 verification/rc7-red.txt、rc7-address-rollback-green.txt、rc7-interface-green.txt。

| 检查 | 结果 | 记录 |
|---|---|---|
| 完整 Go race，真实核心必填 | 91 个顶层通过，1 个 SO_MARK 环境权限跳过，0 失败；8.639 秒 | verification/go-test-rc7.json、go-test-rc7.txt |
| Python 安装器完整测试 | 13 方法、36 次安装执行通过，27.209 秒；另 4 次 stub confirm | verification/install-test-rc7.txt |
| 安装模拟计数 | 33 次假 root + 3 次假 UID 1235 前置退出反例，共 36 次；不是 36+3 | 同上；执行计数沿用已复核的 rc6 测试结构 |
| 真实核心配置 | sing-box 1.12.12 的既有配置及 IPv6 管理配置加载通过 | 完整 Go 日志 |
| 静态检查 | go vet、gofmt、sh -n、Python 编译、CI YAML 及各 run 步骤 bash -n 通过 | verification/static-checks-rc7.json |
| systemd 静态单元验证 | 3 个生成单元通过 systemd-analyze verify，仅替换临时验证路径 | verification/systemd-units-rc7.txt |
| Linux 构建 | amd64 与 arm64 静态构建成功，amd64 version 输出 rc7 | dist/；verification/environment-rc7.json |
| 独立代码复核 | 本次有限修改范围内未发现严重、重要或轻微问题；定向 race 及兼容测试通过 | verification/review-rc7.md |

最终完整测试命令：

```sh
LCG_REQUIRE_CORE=1 LCG_TEST_SING_BOX=/path/to/sing-box go test -race -count=1 -json ./...
python3 -m unittest -v tests/test_install.py
```

Go CLI 测试本次实际 UID 为 0，生产 root 检查没有绕过。Python 安装器使用私有 id、包管理、网络及服务替身，没有执行真实安装。用户审查报告记录了另一沙箱的真实非 root 运行通过；本次环境只映射 UID 0，因此本次未再次执行真实非 root 进程测试，不将假 UID 场景等同于真实非 root 验证。

## 交付和下一阶段

版本、安装器完成提示、对应测试期望、README 及 VM 验收入口更新至 rc7。安装流程及生成服务定义除版本文本外保持 rc6 行为。包内保留有版本标识的历史证据，本轮以 rc7 文件为准。

两个归档从同一目录原子生成，检查中央目录/EOCD、全部 CRC、独立 unzip、gzip 完整读取、归档成员一致性及 SHA256SUMS。保存后重新下载的核验结果与精确摘要见单独交付的《修复与完整性说明》。

真实 Debian/Alpine VPS、TUN/nftables/SO_MARK、systemd/OpenRC 服务运行、重启、180 秒实时时间窗、新 SSH 握手、VRF 和 ARM64 硬件均未在本次验收；远程 CI 未执行。保留 RC 状态。实机操作矩阵为 tests/VM-ACCEPTANCE.md，入口为 tests/vm_acceptance.sh。需要具备带外控制台的可销毁测试 VPS，完成这些项目后才能判断是否定版。
