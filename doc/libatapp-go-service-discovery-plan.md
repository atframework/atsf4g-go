# `libatapp-go` 服务发现与连接层实施计划

本计划面向 `atframework/libatapp-go`、`atframework/libatbus-go` 及主仓业务服维护者，规定 Go 版本对齐 C++ `libatapp`（`etcdcli`、`etcd_module`、`service_discovery_module`、`connectors` 及 `app` 相关接口）的技术方案、协议与配置合同、同名 API 映射、并发与安全约束及验收测试清单。本次实现以本地 C++ 提交 df6b7f6 为基线。以下先列出已运行的验收项目，第 9、10 节保留最初的阶段目标与用例清单。

## 实现与验收（2026-12-02）

| 范围 | 实现与验证 |
| --- | --- |
| 协议、配置 | Go 生成描述符与从 C++ 原始 proto 编译的描述符逐字段相等，包含字段号、类型、枚举和自定义配置选项。Go 测试加载 C++ INI 样本、表达式和环境配置，互通测试让两端读取同一个 YAML。见 [描述符测试](../atframework/libatapp-go/protocol/atframe/atapp_conf_parity_test.go) 与 [配置测试](../atframework/libatapp-go/config_files_test.go)。 |
| etcd 与服务发现 | 主集群、外部集群、租约注册、watch 快照和压缩恢复均有测试。运行期禁用已启用的集群会保留其配置与现有 watch 前缀。租约请求支持取消，独立日志支持启动与就绪后的级别切换。自定义 watch 可接入应用事件循环，注册顺序决定哪个快照负责清理旧节点。见 [客户端测试](../atframework/libatapp-go/etcdcli/etcd_test.go) 与 [watch 回调测试](../atframework/libatapp-go/modules/discovery_watch_test.go)。 |
| 路由 | C++ 参考库为 32 节点生成遍历结果。在全量节点及 metadata 分组上，Go 的八种检索模式均逐项匹配节点 ID 与两个 64 位哈希分量。见 [路由参考向量](../atframework/libatapp-go/etcdcli/etcd_routing_parity_test.go)。 |
| Connector、Endpoint、拓扑 | 单测覆盖排队、超时、共享重试预算、代理移除及切换上游。集成测试主动切断真实 TCP 上的共享代理连接，恢复后检查两个目标各自的 FIFO 顺序及队列清空。热重载测试验证本地继承标签变更会同时刷新对端标签和网关条件。见 [重连测试](../atframework/libatapp-go/connectors/atapp_reconnect_test.go) 与 [跨语言集成测试](../atframework/libatapp-go/atapp_etcd_integration_test.go)。 |
| 生命周期 | 每轮创建 50 个应用，交替执行正常停机和注入初始化失败。Windows race 和 Debian 各运行两轮，每个平台验证 100 次。逐次检查租约撤销、watch 和 TCP 连接归零、端点队列清空、定时器和 worker 停止，以及文件日志写入协程退出。慢模块达到配置的停机时限后只触发一次超时清理。见 [生命周期测试](../atframework/libatapp-go/atapp_lifecycle_test.go)。 |
| 平台与依赖 | Windows 与 Debian 原生进程均已使用独立的 etcd 和同版本 C++ echo 服务完成双向收发。Debian 上的 C++ Debug 参考套件通过 71 个用例。主仓服务测试及 lobbysvr Release 构建通过。AES-GCM 默认优先级按 256、192、128 位验证，两节点加密收发连续通过三次。三库独立构建与测试 `go tool dev verify-standalone -test` 通过。 |

验证命令包括独立子模块的 `go test -count=2 ./...`、Windows 的 `go test -race -count=2 ./...` 和 `go vet ./...`。Debian 上实际运行了应用、连接器、etcd 客户端、发现模块和协议描述符的测试二进制，每个包运行两次。三组短时 fuzz 分别覆盖 watch 与键范围、哈希路由和配置表达式。

Go 1.27.4 的包导出格式需要更新的分析器。本机使用 `golangci-lint v2.15.0`，子模块在 `GOWORK=off` 下运行独立 `go tool -modfile tools.mod atbuild lint`，结果为 0 条诊断。主仓运行 `go tool dev lint`，首阶段检查 `src/` 和 `tools/`，报告 520 条后退出 1，其中 `src/` 下有 467 条、`tools/` 下有 53 条。这两个目录的源码相对 HEAD 无改动，增量检查（`--new-from-rev HEAD`）报告 0 条并退出 0。主仓测试、三库独立构建和测试，以及使用已有生成文件的 lobbysvr Release 构建均退出 0。

TLS 算法与 HTTP 库内部行为按约定排除。Go 通过 `NewAppInstance` 获取发现及路由接口，保留旧 `AppImpl` 的调用签名。需要确定性销毁回调时，发现节点调用 `Close`，连接句柄调用 `Destroy`。句柄的 `Close` 只解绑连接。依赖垃圾回收时，回调时机由 Go 运行时决定。

---

## 1. 核验基线与现状缺口

### 1.1 代码基线

- **C++ 参考实现**：`atsf4g-co/atframework/libatapp`（HEAD `df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff`）及 `atframework/atframe_utils`（MurmurHash3、配置解析、HTTP 封装）。
  - 线上参考：[atapp_conf.proto](https://github.com/atframework/libatapp/blob/df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff/include/atframe/atapp_conf.proto) · [etcdcli 头文件](https://github.com/atframework/libatapp/tree/df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff/include/atframe/etcdcli) · [modules 头文件](https://github.com/atframework/libatapp/tree/df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff/include/atframe/modules) · [connectors 头文件](https://github.com/atframework/libatapp/tree/df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff/include/atframe/connectors) · [C++ 测试集](https://github.com/atframework/libatapp/tree/df6b7f6d0f94de34d87dfd11a4ef9decde8b1dff/test/case)
- **Go 工作区基线**：主仓 `1e94cb314d88`，`libatapp-go` `4c5bdf606f7c`（已移除旧版 `etcd_module` 与 `etcd_module_v2`），`libatbus-go` `7376c60f34a5`。
- **仓库职责边界**：所有 `libatapp` 协议、配置、etcd 客户端、服务发现、连接器与端点管理均在独立子模块 `atframework/libatapp-go` 内实现并通过 `GOWORK=off` 独立编译测试；底层通道能力由 `atframework/libatbus-go` 独立交付；主仓通过 `go.mod` 与子模块引用消费发布版本，严禁跨库导入 `libatbus-go/impl` 或 `atframe-utils-go/*/detail`（遵守 `.golangci.yaml` `depguard` 规则）。

### 1.2 移植前的 Go 代码基线

在接入服务发现与连接层前，需同步修复现有 `libatapp-go` 基础设施中影响双端一致性和运行安全的缺陷：

| 现有文件 | 核验发现的缺口与缺陷 | 处理策略 |
| --- | --- | --- |
| [atapp.go](../atframework/libatapp-go/atapp.go) | 1. **停机忙等死循环（严重）**：`Stop()` 立即调用 `stopAppHandle()` 取消 `appContext`，导致 `internalRunOnce()` 中 `case <-app.appContext.Done():` 在异步停机期间无阻塞立即返回，外层 `for app.IsInited() && !app.IsClosed()` 退化为 100% CPU 空转。<br>2. **停机超时取错字段**：`Stop()` 使用 `GetStopInterval()`（默认 `256ms`）代替 `GetStopTimeout()`（默认 `10s`，回退 `30s`）计算 `stopTimeout`。<br>3. **默认名称与身份不一致**：`LoadConfig` 未将 `ConfigPb.Name` 写入 `config.AppName`；`Init()` 用空的 `GetAppName()` 拼出 `"-0x1234"`（C++ 顺序为 `ConfigPb.Name` → `metadata.name` → `"{type_name}-0x{id:x}"`）；`HashCode` 误用 SHA-256（C++ 为 `name` 的 MurmurHash3 x64 128 大写十六进制，种子 `0x01000193`）；缺失 `Identity` 生成与跨 `Reload` 保持逻辑。<br>4. **`SetFinalizer` 并发隐患**：`CreateAppInstance()` 注册 `runtime.SetFinalizer(ret, destroy)`，GC 协程可能与主流程并发访问内部状态。<br>5. **缺失核心子系统**：无 `bus_node`、内置 `ServiceDiscoveryModule`、`ConnectorLoopback`、`ConnectorAtbus`、`Endpoint` 表与唤醒器、自定义定时器控制器（`custom_timer`）、内置发现管理命令（`enable-discovery`/`disable-discovery`/`list-discovery`）及客户端控制命令发送（`sendLastCommand`）。`SendMessage`/`SendMessageByName` 仅打日志返回 `nil`。 | 阶段 2 修复名称/身份与 CLI 参数；阶段 3 重构单循环事件泵、两阶段停机、`initFailedCleanup` 并移除生命周期 `SetFinalizer`。 |
| [config.go](../atframework/libatapp-go/config.go) | 1. **`pickDuration` 小时单位污染纳秒**：`case "h"` 误将 `tmVal % 1000000000` 赋给 `Nanos`，导致 `"3h"` 变成 `10800s + 3ns`。<br>2. **`pickDuration` 无单位数字报错**：C++ 将无单位纯数字（如 `"10"`）按秒解析，Go 当前对非零无单位数字报错。<br>3. **`pickNumber` 十六进制截断**：先判断 `!unicode.IsDigit` 即 `break`，导致 `"0x1a2b"` 在 `'a'` 处截断；缺少 C++ `\077` 八进制前缀支持。<br>4. **`pickSize` 单位缺失与错位**：缺少 `"tb"`，`"pb"` 误乘 $1024^4$（实为 TiB），且不支持 C++ 单字母/IEC 写法（`K`/`KB`/`KiB`、`M`、`G`、`T`、`P` 大小写不敏感）。<br>5. **布尔字符串兼容不足**：`strconv.ParseBool` 不支持 C++ `dump_pick_logic_bool` 接受的 `yes`/`no`/`enable`/`enabled`/`disable`/`disabled`。<br>6. **缺失格式与外部文件**：未实现 `.conf`（INI）加载、多文档 YAML（`---`）顺序合并及 `atapp.config.external` 外部配置递归加载。 | 阶段 2 全量修复，并用 C++ 同一批 `.yaml`/`.conf`/`.env.txt` 样例逐字段断言。 |
| [atapp_conf.proto](../atframework/libatapp-go/protocol/atframe/atapp_conf.proto) | 缺失 `external_discovery(402)`、`etcd.keepalive.enabled(1)`、`etcd.watcher.enabled(1)`、`gateway.match_scope(10)`、`bus.inherited_labels(113)`、`metadata.scope(4)`、`worker_pool.tick_preserve_interval(4)`、`debug(109)` 等；`atapp_etcd_keepalive` 的 `timeout`/`ttl`/`retry_interval` 仍使用旧字段号 `1/2/3`（C++ 最新为 `101/102/103`）；残留 C++ 已删除的 `metadata.uid(13)`、`metadata.service_subset(23)` 与 4 个 `tls_auth_*` 字段。 | 阶段 2 完整同步 C++ `atapp_conf.proto` 并重新生成 `*.pb.go` 与 `*_mutable.pb.go`。 |
| [etcd.proto](../atframework/libatapp-go/protocol/atframe/etcd.proto) | 旧版 Go 私有协议，字段号及枚举值与 C++ 不兼容（如 watch 事件 `PUT=1/DELETE=2`，C++ 原始事件为 `kPut=0/kDelete=1`）。经全仓检索核验，主仓 `src/`、`install/` 与三个 `atframework/*` 子库均无任何代码引用该文件生成的类型。 | 阶段 2 直接移除 `etcd.proto` 及其生成产物，统一使用 `atapp_conf.proto` 与 `etcdcli` 运行时结构。 |
| [_atapp.discovery.metadata.yaml.tpl](../install/cloud-native/charts/libapp/templates/_atapp.discovery.metadata.yaml.tpl) | 第 14–16 行仍输出 `service_subset`，而 C++ 最新 `atapp_metadata` 已移除字段 `23`。配置加载器对未知字段会忽略，若业务需按 `service_subset` 筛选，直接写在 `metadata` 顶层将失效。 | 盘点 Helm values，如需保留子集路由，迁移至 `metadata.labels` 并在主仓回归测试中覆盖。 |
| [libatbus-go](../atframework/libatbus-go/types/atbus_node.go) | 已具备 `Node`、`Endpoint`、`Connection`、`TopologyRegistry`（含 `UpdatePeer`/`RemovePeer`/`GetRelation`/`CheckPolicy`）、[channel_utility.go](../atframework/libatbus-go/channel/utility/channel_utility.go)（`MakeAddress`/`IsDuplexAddress`/`IsSimplexAddress`/`IsLocalHostAddress`/`IsLocalProcessAddress`）与 [libatbus_error.go](../atframework/libatbus-go/error_code/libatbus_error.go)。`libatapp-go/go.mod` 尚未添加 `github.com/atframework/libatbus-go` 依赖；`mem://` 与 `shm://` 通道在 `libatbus-go` 中待独立补齐，不影响双工控制通道（`ipv4`/`ipv6`/`atcp`/`dns`/`unix`/`pipe`）先行落地。 | 在 `libatapp-go/go.mod` 声明 `libatbus-go` 依赖；`ConnectorAtbus` 完整实现全部 8 种协议分类与可达性检查。 |

---

## 2. Go 包结构与模块分层设计

为保持与 C++ 目录结构（`etcdcli/`、`modules/`、`connectors/`、`atapp`）一一对应，同时满足 Go 禁止循环依赖的要求，在 `atframework/libatapp-go` 内采用单向分层包布局：

```text
atframework/libatapp-go/
├── protocol/atframe/                 # Protobuf 生成包 (atframe_protocol)
│   ├── atapp_conf.proto              # 与 C++ include/atframe/atapp_conf.proto 完全一致
│   ├── atapp_conf.pb.go
│   └── atapp_conf_mutable.pb.go
├── types/                            # 叶子接口与公共类型包 (libatapp_types，不依赖其他业务子包)
│   ├── atapp_types.go                # AppImpl、AppActionSender、Message、MessageSender、CustomCommand 签名
│   ├── atapp_error.go                # ErrorType (EN_ATAPP_ERR_*，-1001 ~ -1804)
│   ├── atapp_module.go               # AppModuleImpl（补充 InitFailedStop/InitFailedTimeout/InitFailedCleanup 可选扩展接口）
│   ├── config_types.go               # ConfigExistedIndex
│   └── connector_types.go            # AddressType 掩码、Connector/Endpoint/Discovery 跨包抽象接口与时钟注入接口 Clock
├── etcdcli/                          # 对应 C++ include/atframe/etcdcli/* (仅依赖 protocol/atframe、types、atframe-utils-go/log)
│   ├── murmur3.go                    # MurmurHash3_x64_128（严格对齐 C++ atframe_utils 实现）
│   ├── etcd_def.go                   # EtcdResponseHeader、EtcdKeyValue、EtcdDataVersion、EtcdWatchEvent、EtcdDiscoveryAction
│   ├── etcd_packer.go                # JSON/Base64 编解码、前缀范围 "+1" 计算、64 位整数兼容解析
│   ├── etcd_transport.go             # HttpRequestExecutor 接口与标准 net/http 实现（TLS/Proxy/DNS/Streaming）
│   ├── etcd_cluster.go               # EtcdCluster 状态机、成员发现、Auth Token 维护、Lease 生命周期、KeepaliveDeletor
│   ├── etcd_keepalive.go             # EtcdKeepalive（key 注册/冲突检查器/值刷新 actor）
│   ├── etcd_watcher.go               # EtcdWatcher（初始 Range 快照、流式 Watch、单键重连探测、Compaction 恢复）
│   └── etcd_discovery.go             # EtcdDiscoveryNode、EtcdDiscoverySet（双索引、Metadata 缓存、一致性哈希环）
├── connectors/                       # 对应 C++ include/atframe/connectors/* (依赖 types、etcdcli、protocol/atframe、libatbus-go)
│   ├── connector_impl.go             # ConnectionHandle、ConnectorBase / ConnectorImpl 接口
│   ├── endpoint.go                   # Endpoint（发送挂起队列、重试、超时唤醒、GC 时间点、Discovery 版本增量同步）
│   ├── connector_loopback.go         # ConnectorLoopback（进程内自发自收异步队列与分批投递）
│   └── connector_atbus.go            # ConnectorAtbus（拓扑关系树决策、直连/代理绑定、指数退避重连、lost_topology 管理）
├── modules/                          # 对应 C++ include/atframe/modules/* (依赖 types、etcdcli、protocol/atframe)
│   ├── etcd_module.go                # EtcdModule（单集群上下文生命周期、配置加载、启动阻塞检查、优雅撤租/Upgrade 保租）
│   └── service_discovery_module.go   # ServiceDiscoveryModule、ServiceDiscoveryClusterContext（主/外部上下文、快照编排、回调）
└── (root package libatapp)           # 对应 C++ atapp.{h,cpp} 与 atapp_conf.{h,cpp}
    ├── atapp.go                      # AppInstance 主事件循环、信号、生命周期、内置模块与内置连接器装配
    ├── atapp_bus.go                  # libatbus.Node 初始化、回调桥接、客户端控制指令发送 sendLastCommand
    ├── atapp_discovery.go            # 全局发现查询、SendMessage 全系列路由重载等价方法、MatchGateway
    ├── atapp_endpoint.go             # Endpoint 双索引表、EndpointWaker 调度、GC 回收
    ├── atapp_command.go              # start/stop/reload/enable-discovery/disable-discovery/list-discovery 命令处理器
    ├── atapp_timer.go                # CustomTimer 控制器与主循环最小堆/时间轮集成
    ├── atapp_id.go                   # SplitIdsByString、ConvertAppIdByString、ConvertAppIdToString
    ├── config.go                     # YAML（含多文档）、环境变量、表达式展开、默认值/上下限/单位解析
    └── config_ini.go                 # .conf (INI) 解析器与 external 外部配置文件加载
```

**依赖方向硬约束**：`protocol/atframe` → `types` / `etcdcli` → `connectors` / `modules` → 根包 `libatapp`。根包将自身实现的宿主窄接口（如 `ConnectorHost`、`DiscoveryModuleHost`）注入 `connectors` 与 `modules`，杜绝子包反向导入根包。同时在根包通过 `type` 别名导出核心类型（如 `EtcdDiscoveryNode = etcdcli.EtcdDiscoveryNode`、`EtcdDiscoverySet = etcdcli.EtcdDiscoverySet`、`Endpoint = connectors.Endpoint`），方便上层业务单包导入。

> **命名约定说明**：遵循 `libatapp-go` 既有代码约定，内部注释与文档将单个 key 的租约绑定写入/检查器区分为“注册项（registration actor）”，将集群级 `/v3/lease/keepalive` 区分为“租约续期”；但所有公开导出的类型与方法名严格保留与 C++ 一致的 `Keepalive` 命名（如 `EtcdKeepalive`、`AddKeepaliveActor`），确保同名 API 对齐。

---

## 3. 协议、配置与打包格式完全对齐规范

### 3.1 `atapp_conf.proto` 同步清单

将 C++ `include/atframe/atapp_conf.proto` 完整同步至 [atapp_conf.proto](../atframework/libatapp-go/protocol/atframe/atapp_conf.proto)（仅保留 Go 所需的 `option go_package = "github.com/atframework/libatapp-go/protocol/atframe"`），执行 `go tool -modfile tools.mod atbuild proto` 重新生成代码。必须逐项核验以下差异：

1. **顶层 `atapp_configure`**：
   - 新增 `atapp_configure_debug debug = 109;`（含 `dump_Permissive` 等调试字段，原样保留 C++ proto 定义）。
   - 新增 `repeated atapp_etcd external_discovery = 402;`。
   - 核对 `remove_pidfile_after_exit = 107`（默认 `true`）、`worker_pool = 301`。
2. **`atapp_etcd`、`atapp_etcd_keepalive`、`atapp_etcd_watcher`**：
   - `atapp_etcd_keepalive`：`bool enabled = 1 [(CONFIGURE) = { default_value: "true" }]`；`timeout = 101`（默认 `"31s"`，最小 `"1s"`）、`ttl = 102`（默认 `"10s"`，最小 `"500ms"`）、`retry_interval = 103`（默认 `"3s"`）。注意旧 Go 版字段号 `1/2/3` 已废弃。
   - `atapp_etcd_watcher`：`bool enabled = 1 [(CONFIGURE) = { default_value: "true" }]`；`retry_interval = 101`（默认 `"15s"`）、`request_timeout = 102`（默认 `"30m"`）、`get_request_timeout = 103`（默认 `"3m"`）、`startup_random_delay_min = 104`、`startup_random_delay_max = 105`。
   - `atapp_etcd_ssl`：移除 C++ 已废弃的 `ssl_client_tls_auth_username(107)`、`ssl_client_tls_auth_password(108)`、`ssl_proxy_tls_auth_username(207)`、`ssl_proxy_tls_auth_password(208)` 四个字段，同步 TLS 版本枚举别名（`option allow_alias = true`）。
3. **网关、总线、元数据与运行时数据**：
   - `atapp_gateway`：新增 `string match_scope = 10 [(CONFIGURE) = { enable_expression: true }]`；确认 `address(1)`、`match_hosts(2)`、`match_namespaces(11)`、`match_labels(12)` 均开启 `enable_expression: true`。
   - `atapp_bus`：新增 `repeated string inherited_labels = 113;`；核对 `topology = 112`、`gateways = 2`、`loop_times = 109`（默认 `1000`）。
   - `atapp_metadata`：新增 `string scope = 4 [(CONFIGURE) = { enable_expression: true }]`；移除 `uid(13)` 与 `service_subset(23)`。
   - `atapp_worker_pool`：新增 `google.protobuf.Duration tick_preserve_interval = 4` 及 Windows minidump 相关枚举/消息定义。
   - `atapp_discovery` 与 `atapp_topology_info`：核对 `atapp_discovery`（`id=1`..`atbus_protocol_min_version=22`）及 `atapp_topology_info`（`id=1`..`data=11`）全部字段号、类型与 C++ 完全一致。
4. **自动化 Descriptor 门禁**：单元测试通过 `protodesc` / `protoreflect` 对 `atapp_conf.proto` 的消息名、字段号、字段类型、基数、`oneof`、`map`、枚举值及 `CONFIGURE` 扩展选项建立快照断言，防止后续手改偏离。

### 3.2 配置加载器完整兼容规则

同一份 `.yaml`、`.conf`（INI）和环境变量输入在 C++ 与 Go 两端必须产出完全相同的 `AtappConfigure`、`AtappLog` 与 `ConfigExistedIndex`：

1. **多源加载与覆盖优先级**（对齐 `app::reload` 与 `atapp_conf.cpp`）：
   - 命令行参数（`-id`、`-id-mask`、`-c/--conf/--config`、`-p/--pid`、`--upgrade`、`--startup-log`、`--startup-error-file`）均支持环境变量表达式展开，且 `-id` 高于配置文件 `atapp.id`。
   - 配置文件按扩展名分派：`.yml`/`.yaml` 走 YAML 加载器，其余（如 `.conf`/`.ini`）走 INI 加载器。
   - **多文档 YAML**：使用 `yaml.NewDecoder` 循环读取流中所有非空文档并按顺序合并至根节点列表。
   - **外部配置 `atapp.config.external`**：按配置列表顺序加载外部文件（记录已加载规范化路径集合防止循环包含），外部文件填充缺省项，主文件与环境变量按 C++ 既有覆盖顺序生效。
   - **环境变量覆盖**：在文件加载完成后执行 `LoadConfigFromEnv`（前缀 `"ATAPP"` / `"ATAPP_LOG"`），最终仅对未出现在 `ExistedSet` 中的叶子标量/`Duration`/`Timestamp` 字段写入 `CONFIGURE.default_value`（跳过已设置其他分支的 `oneof` 字段，且 `repeated` 字段不填默认值）。
2. **INI（`.conf`）语法规则**：
   - 支持 `[section.subsection]` 节头、`a.b.c = value` 点分路径、`#` 与 `;` 注释、引号包裹值与转义、`repeated` 标量多行追加、`repeated` 消息按 `.0.`/`.1.` 索引展开、`map` 按子键展开，以及日志旧版 `cat` 别名兼容（`category` 优先，不存在时回退查找 `cat`）和未识别日志后端属性写入 `unresolved_key_values`。
3. **标量、时长、容量与表达式解析修正**：
   - **表达式展开**（`ExpandExpression`）：递归深度上限 `32`（超限原样返回防栈溢出）；支持 `\$` 转义、裸变量 `$VAR`（仅 `[A-Za-z0-9_]`，遇 `.` 或 `-` 停止）、花括号变量 `${VAR}`（允许 `.`、`-`、`/` 等任意非闭合大括号字符以兼容 K8s 标签）、`${VAR:-default}`（未定义或为空串时取 `default`）、`${VAR:+word}`（已定义且非空时取 `word`）及多层嵌套；当 `CONFIGURE.enable_expression == true` 时对字段值、`default_value` 及 `map` 的 key 和 string value 均执行展开。
   - **时长解析**：支持 `ns`、`us`、`ms`、`s`、`m`、`h`、`d`、`w`（大小写不敏感）及负数符号；**无单位纯整数按秒（`s`）解析**；修复 `"h"` 分支清零 `Nanos = 0`。
   - **容量大小（`size_mode: true`）**：支持十进制/十六进制（`0x`/`0X` 含 `a-fA-F`）/八进制（`0o` 及 `\0`）数值后接可选空白与单位：空或 `B`（$\times 1$）、`K`/`KB`/`KiB`（$\times 1024$）、`M`/`MB`/`MiB`（$\times 1024^2$）、`G`/`GB`/`GiB`（$\times 1024^3$）、`T`/`TB`/`TiB`（$\times 1024^4$）、`P`/`PB`/`PiB`（$\times 1024^5$），大小写不敏感，带溢出饱和保护。
   - **逻辑布尔值**：`""`、`"0"`、`"false"`、`"no"`、`"disable"`、`"disabled"`（大小写不敏感）解析为 `false`，其余非空字符串（如 `"1"`、`"true"`、`"yes"`、`"enable"`、`"enabled"`）解析为 `true`。
   - **枚举别名与数值**：支持枚举名、C++ `ENUMVALUE.alias_name`（`case_sensitive` 选项控制大小写）及十进制整数值，未命中时回退至 `CONFIGURE.default_value` 或枚举首个零值。
   - **上下限裁剪**：解析后严格按 `CONFIGURE.min_value` 与 `CONFIGURE.max_value` 裁剪（如 `tick_interval` 下限 `1ms`、`etcd.init.tick_interval` 下限 `16ms`）。

### 3.3 Proto 默认值与 C++ 运行时回退值对照表

C++ 在代码构造器与 `load_cluster_conf` 中存在“通过 `parse_configures_into` 加载时取 proto 默认值，但直接传空 protobuf 消息或配置显式为 `<= 0` 时走 C++ 运行时回退值”的双层逻辑。Go 必须同时对齐两层默认值（`CASE_TEST(atapp_etcd_watcher_unit, set_conf_from_protobuf_default_values)` 直接验证此行为）：

| 配置项 | Proto `CONFIGURE` 默认值 | 空 Protobuf / `<= 0` 时 C++ 运行时回退值 | 关键说明 |
| --- | --- | --- | --- |
| `timer.tick_interval` | `32ms`（最小 `1ms`） | `32ms` | 主循环每次 tick 步长 |
| `timer.stop_timeout` | `10s` | `30s`（`ATAPP_DEFAULT_STOP_TIMEOUT`） | Go 现有代码误用了 `stop_interval`，必须修正 |
| `timer.stop_interval` | `256ms` | `256ms` | 停机阶段轮询步长 |
| `timer.message_timeout` | `8s` | `8s` | `Endpoint` 挂起消息默认超时（`0` 时不超时或取此回退，按配置语义：配置加载缺省为 `8s`，显式 `<=0` 则不过期） |
| `timer.initialize_timeout` | `10s` | `30s` | `setup_atbus` 连父节点及 `sendLastCommand` 超时 |
| `bus.endpoint_gc_timeout` | `60s` | `60s` | `Endpoint` 无连接句柄后的延迟回收时间 |
| `bus.loop_times` | `1000` | `1000` | 单轮 `Endpoint` 重试与 `Loopback` 投递最大批大小 |
| `etcd.init.timeout` | `5s` | `5s` | `EtcdModule.Init` 启动期等待集群 `Ready` 的上限 |
| `etcd.init.tick_interval` | `256ms`（最小 `16ms`） | `256ms` | 启动阻塞循环推进间隔 |
| `etcd.request.timeout` | `15s` | `10s`（若计算 HTTP 超时 `<= 0` 再兜底 `30s`） | 单次常规 etcd HTTP 请求超时 |
| `etcd.request.connect_timeout` | `0s`（未设默认串） | `0`（不单独限制，受请求超时约束；构造器初始值 `5s`） | Go `net.Dialer.Timeout` 在 `> 0` 时启用 |
| `etcd.request.initialization_timeout` | `3s` | `3s` | `member/list`、`authenticate`、`user/get`、`lease/grant`、`lease/keepalive` 使用此超时 |
| `etcd.cluster.retry_interval` | `1m` | `1m` | 集群异常时重试间隔 |
| `etcd.cluster.update_interval` | `5m` | `5m` | `auto_update=true` 时定期刷新成员列表间隔 |
| `etcd.keepalive.timeout` | `31s`（最小 `1s`） | `16s` | `/v3/lease/grant` 申请的 `TTL = seconds + (nanos > 0 ? 1 : 0)` 秒 |
| `etcd.keepalive.ttl` | `10s`（最小 `500ms`） | `5s` | `/v3/lease/keepalive` 续租发送间隔 |
| `etcd.keepalive.retry_interval` | `3s` | `3s` | 注册写入或续租失败后的重试间隔 |
| `etcd.keepalive.retry_times` | 未暴露在 proto（构造器 `8`） | `8` | `EtcdKeepaliveDeletor` 删除旧 key 的最大重试次数 |
| `etcd.watcher.request_timeout` | `30m` | `1h`（`3600000ms`） | 长连接 `/v3/watch` 单次流超时 |
| `etcd.watcher.retry_interval` | `15s` | `15s`（`15000ms`） | Watch 错误后的退避间隔 |
| `etcd.watcher.get_request_timeout` | `3m` | `3m`（`180000ms`） | 初始快照 `/v3/kv/range` 请求超时 |
| `ConnectorAtbus` 重连参数 | 内部默认常量 | 起始 `8s`，指数翻倍，上限 `60s`，最多 `5` 次；`lost_topology_timeout = 120s` | 对齐 `atapp_connector_atbus` 构造器 |

### 3.4 节点身份生成与 Protobuf JSON 注册格式

1. **App 身份字段生成顺序**（`app::reload` 与 `app::init`）：
   - `id`：命令行 `-id` 优先于 `atapp.id`，使用 `id_mask`（命令行 `-id-mask` 优先于 `atapp.id_mask`）经 `ConvertAppIdByString` 转换。
   - `name`：`atapp.name` 非空时取 `atapp.name`；否则若 `atapp.metadata.name` 非空取 `atapp.metadata.name`；否则格式化为 `fmt.Sprintf("%s-0x%x", typeName, id)`。
   - `hostname`：`atapp.hostname` 非空时覆盖进程主机名，否则取 `os.Hostname()`。
   - `hash_code`：当 `atapp.hash_code` 为空且 `name` 非空时，计算 `h1, h2 := etcdcli.MurmurHash3X64_128([]byte(name), 0x01000193)`，格式化为 `fmt.Sprintf("%016X%016X", h1, h2)`（32 个大写十六进制字符）。
   - `identity`：首次为空时，按顺序将 `abs(execute_path)`、`abs(conf_file)`、`strconv.FormatUint(id, 10)`、`name`、`hostname` 中非空项以 `"\n"` 连接（首项前不加换行，后续每项前加 `"\n"`），取 SHA-256 小写十六进制字符串；一旦确定，后续 `Reload()` 保持不变（除非配置显式指定新的 `atapp.identity`）。
   - `stateful_pod_index`：未显式配置（`< 0` 或未出现在 `ExistedSet`）时，截取 `hostname` 最后一个 `'-'` 之后的十进制非负整数后缀（K8s StatefulSet 序号），解析失败则为 `0`。
2. **`PackDiscovery(out *AtappDiscovery)` 与 `PackTopology(out *AtappTopologyInfo)`**：
   - `PackDiscovery`：写入 `id`、`name`、`hostname`、`pid`、`identity`、`version`（`atapp.app_version`）、`hash_code`、`type_id`、`type_name`、`area`、`metadata`、`gateways`、`listen`（优先取 `bus_node.GetListenList()` 实际监听地址，若 `bus_node` 未启动则取 `atapp.bus.listen`）、`runtime.stateful_pod_index`、`atbus_protocol_version`（`libatbus` 当前协议版本）与 `atbus_protocol_min_version`（`custom_data` 与 C++ 一致暂不自动塞入，保留字段位）。
   - `PackTopology`：写入 `id`、`name`、`hostname`、`pid`、`identity`、`version`、`upstream_id`（优先取 `bus_node.GetUpstreamEndpoint().GetId()`；若当前无上游连接但配置了 `bus.proxy` 对应 ID 则保持 C++ 一致的取值）与 `data.label`（`atapp.bus.topology.data.label`）。
3. **注册值 JSON 与 etcd Gateway Base64 双层编码**：
   - 内层 payload（`atapp_discovery` / `atapp_topology_info`）序列化为 JSON 对象，必须满足：
     - 字段名使用 **proto 原始 `snake_case` 名称**（`UseProtoNames: true`，禁止 camelCase）；
     - 枚举输出为 **整数值**（`UseEnumNumbers: true`）；
     - 64 位整数（`id`、`type_id`、`upstream_id`）：C++ `rapidjson_loader_dump_to` 直接输出 JSON 数值 token（不加引号），解析端 `rapidjson_loader_parse_to` 同时接受 JSON 数值与十进制/十六进制字符串；Go 侧使用定制编解码器（或对 `protojson` 输出做受控数值化处理 + 兼容解析器），确保 `uint64`/`int64` 序列化为不带引号的整数 JSON 字面量以供 C++ 原样比较，同时反序列化同时兼容数值与引号字符串，并忽略未知字段（`DiscardUnknown: true`），省略 proto3 零值标量与空集合。
   - 外层 etcd HTTP Gateway 请求：通过 `etcd_packer` 对 `key`、`range_end`、`value` 做标准 Base64（`base64.StdEncoding`）编码。

---

## 4. `etcdcli`、`EtcdModule` 与 `ServiceDiscoveryModule` 详细设计

### 4.1 `etcdcli` 核心组件与 HTTP v3 Gateway 协议合同

采用纯 Go `net/http` 实现可注入的 `HttpRequestExecutor` 接口，精确对接 C++ 使用的全部 10 个 etcd v3 HTTP/JSON Gateway 端点（均为 `POST`，`Content-Type: application/json`）：

| 端点路径 | 请求体关键字段 | 响应处理与状态转换要点 |
| --- | --- | --- |
| `/v3/cluster/member/list` | `{}`（空串或 `{}`） | 解析 `members[].clientURLs` 更新 `hosts_`（忽略空 URL），初始化期成功后若开启租约则立即发起 `lease/grant`。 |
| `/v3/auth/authenticate` | `{"name":"...","password":"..."}` | `authorization` 按首个 `:` 拆分为 `username:password`；响应提取 `token`，设置后续请求头 `Authorization: <token>`（**原始 token，不加 `Bearer ` 前缀**）。 |
| `/v3/auth/user/get` | `{"name":"..."}` | 因 `/v3/lease/keepalive` 不会续期 etcd simple token，每 `2m`（`auth_user_get_retry_interval`）调用一次续期令牌。 |
| `/v3/kv/range` | `key`, `range_end`, `limit`, `revision` | `range_end == "+1"` 时将 `key` 末尾非 `0xff` 字节 `+1` 并截断尾部连续 `0xff`；若 `key` 全为 `0xff` 则写入 Base64(`"\x00"`) 表示无上界。 |
| `/v3/kv/put` | `key`, `value`, `lease`, `prev_kv`, `ignore_value`, `ignore_lease` | `EtcdKeepalive` 写入成功后置 `has_data = true`。 |
| `/v3/kv/deleterange` | `key`, `range_end`, `prev_kv` | `EtcdKeepaliveDeletor` 清理已写 key 时使用 `range_end = "+1"`（前缀删除），HTTP `404` 视为已删除成功，其余错误最多重试 `keepalive_retry_times`（默认 `8`）次。 |
| `/v3/watch` | `{"create_request":{...}}` | 长连接流式响应；使用 `encoding/json.Decoder` 逐帧解码流式 JSON 对象，剥离可选外层 `{"result": ...}` 包装。 |
| `/v3/lease/grant` | `{"ID": 0, "TTL": N}` | 获得 `ID` 后写入 `lease_`，置 `kRunning = true`，若从非 Running 切入则触发 `on_event_up` 回调并立即驱动所有注册项 `Active()`。 |
| `/v3/lease/keepalive` | `{"ID": lease}` | 若响应不含 `"TTL"` 或 `TTL <= 0`，判定租约丢失，重新发起 `/v3/lease/grant`。 |
| `/v3/kv/lease/revoke` | `{"ID": lease}` | 注意路径为 **`/v3/kv/lease/revoke`**（非 `/v3/lease/revoke`）；`Close(wait, revokeLease=true)` 时发送撤租请求。 |

**`etcdcli` 关键状态机与边界修正**：

1. **认证失效判定**（`checkAuthorizationExpired`）：满足以下任一条件立即清空缓存的 `authorization_header_` 并在下轮重认证：
   - HTTP 状态码为 `401`；
   - 响应 JSON 顶层或 `"error"` 子对象含 `"code": 16`（gRPC `UNAUTHENTICATED`）；
   - HTTP 状态码为 `400` 或 `412` 且响应体包含子串 `"authenticat"`。
2. **故障切换与统计（`EtcdClusterStats`）**：
   - 严格统计 `SumErrorRequests`、`ContinueErrorRequests`、`SumSuccessRequests`、`SumCreateRequests`。
   - 请求超时或网络失败时标记 `kPrevRequestTimeout` 并轮换随机选择下一个可用节点。
   - **C++ SSL/Proxy 历史缺陷修正说明**：C++ `etcd_cluster.cpp` 误将 `proxy` 与客户端证书设置包裹在 `ssl_min_version != kDisabled` 分支内，且将毫秒传给了以秒为单位的 `CURLOPT_DNS_CACHE_TIMEOUT`。Go 实现在 `https://`、配置了任意 SSL 证书或配置了代理时均正常应用对应 `tls.Config` / `Proxy` 设置，并按真实时间单位设置 `connect_timeout` 与 DNS 缓存，确保配置语义正确生效。
3. **`EtcdCluster` `Running` 与 `Ready` 区分**：
   - `IsAvailable()` == `!Closing && Running && (!EnableLease || Lease != 0)`。
   - `Ready`：当 `!EnableLease` 时初始化完成即 `Ready`；当 `EnableLease` 时，需拿到非零 `Lease` 且当前 `keepalive_actors_` 中所有项均满足 `IsCheckRun() && IsCheckPassed()`（若未注册任何 actor，拿到 `Lease` 即 `Ready`）。
4. **`EtcdKeepalive`（注册与冲突检查器）**：
   - `DefaultChecker(identity)`：首次挂载或切换集群时先发单键 `/v3/kv/range` 检查远端现存值 `checked`：
     - `checked` 为空（key 不存在）→ 通过（`true`）；
     - 本机 `identity != ""` 且 `checked` 可解析为 `AtappDiscovery` → 当 `checked.identity == ""` 或 `checked.identity == identity` 时通过（同实例重启/热升级接管），否则拒绝（防 ID/名称冲突覆盖存活节点）；
     - 其余情况比较 `value == checked`。
   - 检查未通过（`!IsCheckPassed()`）时禁止执行 `put`。
   - `RemoveKeepalive(actor)`：调用 `actor.Close(false)`，**仅当 `actor.HasData() == true` 时**创建 `EtcdKeepaliveDeletor` 异步删除；若同 `path` 随后重新调用 `AddKeepalive`，立即取消尚未完成的同路径 `Deletor`；而集群整体 `Close(wait, revokeLease)` 时对所有 actor 调用 `Close(false)` 但**不创建单键 Deletor**（普通停机靠 `revokeLease` 一次性清理全部关联 key，热升级 `upgrade_mode = true` 则保留 lease 与 key 供新进程接管）。
5. **`EtcdWatcher`（快照、增量与断流恢复）**：
   - **初始阶段（`last_revision == 0`）**：发送 `/v3/kv/range`（`path`, `range_end`, `timeout = get_request_timeout`），收到响应头 `revision = R` 后组装 `EtcdWatchResponseSnapshot{Snapshot: true, Header: H, Events: kvs}` 触发回调，更新 `last_revision = R`，随后发起 `start_revision = R + 1` 的 `/v3/watch`。
   - **常规长轮询结束/超时重连（`is_retry_mode == true`）**：先发起一次单键探测 `range(path, "")`（用于触发可能的 Auth 刷新或坏节点切换，**不触发用户快照回调、不重置 `last_revision`**），探测成功后继续从 `last_revision + 1` 建立 `/v3/watch`。
   - **历史压缩恢复**：当收到 `canceled == true` 且 `previous_revision < compact_revision` 时，将 `last_revision` 归零，下一轮自动重新拉取全量快照并清理过期节点。
   - **事件类型解析**：JSON 事件缺省 `"type"` 时按 `kPut(0)` 处理；字符串 `"DELETE"`（大小写不敏感）或非零整数按 `kDelete(1)` 处理。
   - **修复 C++ 空指针日志隐患**：`startup_random_delay_min > 0` 延迟等待期间 `rpc_opr_` 尚未创建，日志直接输出 `path` 而非解引用请求对象。

### 4.2 `EtcdModule` 与 `ServiceDiscoveryModule` 编排规则

1. **键路径规范**：
   - `GenerateEtcdPath("")` 返回 `"/"`；非空字符串末尾若已是 `'/'` 或 `'\\'` 则原样保留，否则追加 `'/'`。
   - 三个注册键路径（仅当对应配置开启且节点有合法 `id`/`name` 时注册）：
     - `by_id`：`"{base}by_id/{name}-{decimal_id}"`（仅 `app.GetId() != 0` 时创建）
     - `by_name`：`"{base}by_name/{name}-{decimal_id}"`（仅 `app.GetAppName() != ""` 时创建）
     - `topology`：`"{base}topology/{name}-{decimal_id}"`（仅主上下文 `cluster_context_` 且 `app.GetId() != 0` 时创建；**`external_discovery` 上下文仅处理 discovery，不注册也不 watch `topology`**）
   - 三个内置 Watcher 路径：`"{base}by_id"`、`"{base}by_name"`、`"{base}topology"`，均使用 `range_end = "+1"` 与 `prev_kv = true`。
   - **无包体 `DELETE` 回退解析**（`Unpack`）：收到 `kDelete` 且 `kv.Value` 与 `prev_kv.Value` 均为空时，截取 key 最后一个 `'/'` 后的文件名，再按**最后一个 `'-'`** 拆分为 `{name}` 与十进制 `{id}`；若不含 `'-'` 则兼容旧格式按纯数值/十六进制 ID 解析。
2. **`EtcdModule.Init` 启动期有界驱动**：
   - 若 `!etcd.enable || len(etcd.hosts) == 0`，直接禁用并返回成功。
   - 启动期在 `etcd.init.timeout` 截止前按 `etcd.init.tick_interval` 驱动集群与 HTTP 事件：
     - `cluster.IsReady()` → 成功退出；
     - 任一内置注册项 `IsCheckRun() && !IsCheckPassed()`（如 `identity` 冲突）→ 立即返回 `EN_ATAPP_ERR_DISCOVERY_DISABLED` / 初始化失败；
     - 任一注册项 `GetCheckTimes() >= 5` 或 `cluster.GetStats().ContinueErrorRequests > 5` 或到达 `init.timeout` → 返回超时/初始化错误，交由 `AppInstance.initFailedCleanup` 逆序撤租清理。
3. **`external_discovery` 与多 Context 精确门控规则（修正原草案偏差）**：
   - **主开关约束**：与 C++ `service_discovery_module.cpp` 严格一致，`etcd.enable` 是整个 `ServiceDiscoveryModule` 的总门控（`IsDiscoveryEnabled() == mainEtcd.IsEtcdEnabled() && discoveryEnabled`）。若主 `etcd.enable == false`，模块直接跳过初始化，`external_discovery` 不会独立运行。交叉发现场景（如 `external_discovery_cross_only`）通过主 `etcd: {enable: true, keepalive.enabled: true, watcher.enabled: false}` 搭配 `external_discovery: [{enable: true, keepalive.enabled: false, watcher.enabled: true}]` 实现。
   - **跨 Context 冲突隔离**：全局视图 `global_discovery_` 与 `topology_info_set_` 为每个条目记录首次写入的 `context_id`（对应 C++ `context_addr`）。不同 Context 上报相同节点 `id` 或 `name` 时，**先到者保留，其他 Context 的冲突 `PUT` 与 `DELETE` 均被忽略**（`CASE_TEST(atapp_etcd_module, diff_context_snapshot_isolation)`）。
   - **快照生命周期与残留清理**：
     - 每个 Context 维护独立的 `discovery_snapshot_index_`（位掩码：`by_id = 0x01`、`by_name = 0x02`）与 `topology_snapshot_index_`（`0x01`）。
     - 同一 Context 内首个触发 `Snapshot == true` 的 Watcher 负责完整快照事务：依次触发 `on_load_*_snapshot` → 逐条合并快照事件 → **仅清理 `context_id == 当前 Context` 且不在本次快照活跃集合中的旧节点/旧拓扑**（绝不误删其他 Context 的节点）→ 置位快照掩码并触发 `on_*_snapshot_loaded`。
     - `HasDiscoverySnapshot()` / `HasTopologySnapshot()` 及最近 `Header` 查询均反映主 `cluster_context_` 状态。
   - **停机顺序**：`ServiceDiscoveryModule.Stop()` 先**逆序**停止所有 `external_cluster_contexts_`，待全部外部上下文关闭完成后再停止主 `cluster_context_`；若存在在途异步撤租请求，`Stop()` 返回 `(false, nil)` 挂起等待主循环在停机阶段继续驱动。
4. **注册刷新与事件合并规则**：
   - `Tick` 中始终**先调用 `UpdateKeepaliveTopologyValue()`，再在集群 `kRunning` 时调用 `UpdateKeepaliveDiscoveryValue()`**。
   - **Discovery 合并**（`updateInternalWatcherEvent`）：
     - `atapp_discovery_equal` 比较 `area`（`zone_id`/`region`/`district`）与完整 protobuf 等价性；
     - 同实例且内容未变 → `node.UpdateVersion(ver, true)`（单调递增升级）且不触发回调；
     - 新节点或内容变化 → 构造新 `EtcdDiscoveryNode`（`CopyFrom` 覆盖版本三元组）替换 `global_discovery_` 中的旧实例，先通知 `App.TriggerEventOnDiscoveryEvent(kPut, node)`（更新已存在的 `Endpoint` 并广播给全部 `Connector`），再按注册顺序调用 `on_node_event_` 订阅者；
     - `kDelete` → 从 `global_discovery_` 移除后，若对应 `Endpoint` 已无连接句柄则移除该 `Endpoint`，再通知 `Connector` 与 `on_node_event_` 订阅者。
   - **Topology 合并**：
     - 先对已有记录执行 `changed := TopologyUpdateVersion(&storage, incomingVer, true)`（任一 `create_revision`、`modify_revision`、`version` 严格变大才返回 `true`，且 `create_revision` 或 `modify_revision` 变大时同步刷新 `storage.Version.Version = incomingVer.Version`）；
     - `AtappTopologyEqual` **仅比较 `id`、`upstream_id`、`name`、`data.label`**（忽略 `pid`、`hostname`、`identity`、`version`）：若相等则返回 `false`；
     - 若内容不等但 `!changed`（乱序旧包），**直接丢弃返回 `false`**；
     - 真正变更时先触发 `App.TriggerEventOnTopologyEvent`（更新 `bus_node.GetTopologyRegistry()` 与 `ConnectorAtbus`），再按序通知 `on_topology_info_event_` 订阅者。
     - **本节点防抖保护**：`App.TriggerEventOnTopologyEvent` 处理 `kDelete` 时，若 `topology_info.GetId() == app.GetId()`，**禁止**从 `TopologyRegistry` 和 `ConnectorAtbus` 中删除自身节点。
   - **自定义扩展接口**：完整开放 `GetRawEtcdCtx()`、`AddKeepaliveActor(val, path)`（`val` 为空时自动打包本机 `AtappDiscovery` JSON 回填）、`AddWatcherById` / `AddWatcherByName` / `AddWatcherTopology` / 自定义路径 `EtcdWatcher` 创建及按指定 `ServiceDiscoveryClusterContext` 挂载回调的能力。

---

## 5. `EtcdDiscoverySet` 索引与策略路由算法规范

### 5.1 双索引、有序视图与二分查找比较器（修正原草案偏差）

`EtcdDiscoverySet` 维护 `nodeByID map[uint64]*EtcdDiscoveryNode`（忽略 `id == 0`）与 `nodeByName map[string]*EtcdDiscoveryNode`（忽略 `name == ""`），同 ID 或同名再次 `AddNode` 时先清理被冲突顶替的旧索引及关联缓存：

1. **`GetSortedNodes(metadata *AtappMetadata)` 排序比较器（`roundRobinCompareIndex`）**：
   依次比较：
   1. `l.Runtime.StatefulPodIndex != r.Runtime.StatefulPodIndex`（升序）；
   2. `l.Id != r.Id`（升序）；
   3. `l.NameHash != r.NameHash`（128 位二元组 `(First, Second)` 字典序，种子 `0x01000193`）；
   4. `l.Name < r.Name`（字典序）。
2. **`LowerBoundSortedNodes` / `UpperBoundSortedNodes(id uint64, name string, metadata *AtappMetadata)` 查找比较器**：
   > **关键对齐点**：C++ 的 `lower_bound_compare_index` / `upper_bound_compare_index` **不比较 `stateful_pod_index`**，且对 `name` 采用前缀比较：
   1. 先比较 `id`（`node.Id != searchId` 时按无符号升序返回）；
   2. 若 `searchName == ""`：视为相等（即纯按 `id` 查找上下界）；
   3. 若 `searchName != ""`：先比较 `node.NameHash` 与 `MurmurHash3X64_128([]byte(searchName), 0x01000193)`；若哈希仍相同，比较 `node.Name` 前 `len(searchName)` 个字节与 `searchName` 的字节序（等价于 C++ `UTIL_STRFUNC_STRNCMP(l_name, r_name, searchName.size())`）。
   Go 侧使用 `sort.Search` 精确复现上述两个比较函数，返回只读切片视图及下标。

### 5.2 Metadata 索引与局部缓存失效

1. **空规则快速路径**：当 `metadata == nil` 或满足 `IsMetadataEmpty`（`api_version`、`kind`、`group`、`scope`、`namespace_name`、`name` 全为空串 **且 `len(labels) == 0`**——注意若 `labels` 含有值为 `""` 的键，`len(labels) > 0`，**不视为空**）时，直接使用 `defaultIndex` 缓存，不写入 `metadataIndex`，保证 `MetadataIndexSize()` 仍为 `0`（`CASE_TEST(atapp_discovery, get_discovery_by_metadata)` 第 172 行断言）。
2. **Go Map 规范化键（`metadataKey`）与筛选规则（`MetadataFilter`）**：
   - 因 Go `*AtappMetadata` 含 map 不可直接作为 `map` 键，将 `AtappMetadata` 的 6 个字符串字段与按字典序排列的 `labels` 键值对编码为不可变可比较键（同时验证与 C++ `metadata_equal_type` 完全等价：6 个字段相等且 `labels` 长度与全部键值完全一致）。
   - `MetadataFilter(rule, target)`：对 `rule` 中非空的 `api_version`、`kind`、`group`、`scope`、`namespace_name`、`name` 要求与 `target` 完全相等；对 `rule.labels` 中 **`value != ""`** 的项要求 `target.labels` 存在该键且值相等；`rule` 中为空串的字段或 `value == ""` 的 label 项全部跳过（通配）。
3. **局部缓存失效（`clearCache`）**：节点新增或移除时，始终清空 `defaultIndex`；对 `metadataIndex` 仅删除“`referenceCache` 包含该变动节点”或“`MetadataFilter(rule, node.Metadata)` 为真”的缓存项，**未受影响的子集缓存保留其有序数组、哈希环及当前 `roundRobinIndex` 游标**；当某个 `metadata` 子集筛选结果为空时，不保留空项（`MetadataIndexSize()` 递减为 `0`）。

### 5.3 一致性哈希环与八种检索模式

1. **哈希函数与种子**：
   - 实现 `etcdcli.MurmurHash3X64_128(data []byte, seed uint32) (uint64, uint64)`，严格按 C++ `murmur_hash.cpp` 的小端 64 位块读取、旋转常数与 `fmix64` 实现（单测必须验证 `"Hello World!"` + `seed=42` 输出 `(0xa7bc102ca798f8dc, 0x3c957070a5f9fa3e)`）。
   - 查询键默认种子：`LIBATAPP_MACRO_HASH_MAGIC_NUMBER = uint32(0x01000193)`。
   - 标量查询键字节序：`uint64` 与 `int64` 查询键均转为 **8 字节小端序**（`binary.LittleEndian.PutUint64(buf[:], uint64(key))`）后送入 MurmurHash3，故 `int64(123)` 与 `uint64(123)` 命中同一节点。
2. **虚拟节点构环（`HASH_POINT_PER_INS = 80`）**：
   - 先遍历 `nodeByName`：对每个 `name != ""` 的节点，以 `[]byte(name)` 和种子 `uint32(0)..uint32(79)` 生成 80 个虚拟点；
   - 再遍历 `nodeByID`：仅对 `name == ""` 且 `id != 0` 的节点，以 `id` 的 8 字节小端字节序和种子 `uint32(0)..uint32(79)` 生成 80 个虚拟点；
   - 虚拟点排序规则：先比 128 位 `HashCode (First, Second)`，哈希碰撞时调用 `roundRobinCompareIndex(l.Node, r.Node)` 决胜。
3. **紧凑环（`Compact`）构建**：
   - 遍历有序 `hashingRing`，对连续满足 `nodeEqual`（两边 `id != 0` 时比 `id ==`，否则比 `name ==`）的虚拟点段，**仅保留每段最后一个虚拟点**；
   - **环尾回绕合并**：处理最后一段时，若 `compactRing` 非空且最后一段的节点与 `compactRing[0].Node` 满足 `nodeEqual`，则丢弃最后一段（使其自然回绕归入首段）。
4. **`LowerBoundNodeHashByConsistentHash` 八种 `SearchMode` 位掩码（`0x00..0x07`）**：
   - 位定义：`bit0(0x01) = Compact`（选 `compactRing` 还是完整 `hashingRing`）、`bit1(0x02) = UniqueNode`（输出中每个物理节点最多出现一次）、`bit2(0x04) = Next`（排除起始点自身）。
   - 8 个枚举常量：`SearchModeAll(0)`、`SearchModeCompact(1)`、`SearchModeUniqueNode(2)`、`SearchModeCompactUniqueNode(3)`、`SearchModeNextNode(4)`、`SearchModeNextCompact(5)`、`SearchModeNextUniqueNode(6)`、`SearchModeNextCompactUniqueNode(7)`。
   - **`Next` 排除规则差异（严格对齐 `atapp_discovery_test.cpp`）**：
     `if excludeSelf && (uniqueNode || key.HashCode == point.HashCode) && nodeEqual(point.Node, key.Node)` 则跳过。即：在 `NextNode`/`NextCompact`（非 Unique）模式下，仅跳过与 `key` 哈希值完全相同的那一个虚拟点（环总点数减 1 或少若干合并点）；在 `NextUniqueNode`/`NextCompactUniqueNode` 模式下，跳过 `key.Node` 的全部虚拟点（物理节点数减 1）。
   - 遍历以 `len(out)`、环总长 `len(ring)` 及（`UniqueNode` 时）索引内独立节点总数为三重上界，绝不发生死循环。

---

## 6. 连接层抽象、`Endpoint` 队列与 `ConnectorAtbus` 拓扑管理

### 6.1 `ConnectorImpl`、`ConnectionHandle` 与 `MatchGateway`

1. **连接器协议注册与地址分类**：
   - `AddressType` 位掩码：`AddressTypeNone(0x00)`、`AddressTypeDuplex(0x01)`、`AddressTypeLocalHost(0x02)`、`AddressTypeLocalProcess(0x04)`。
   - `AppInstance.AddConnector` 按小写 scheme 注册 `GetSupportProtocols()`；若同一 scheme 重复注册，打印 Warning 并由后注册者接管新连接，旧连接器继续维护已绑定句柄。
   - **显式句柄接管语义**：C++ 通过 `0 == res && handle.use_count() > 1` 判断连接器是否接管了 `handle`。Go 无引用计数，规定 `ConnectorImpl.OnStartConnect` 签名为 `OnStartConnect(discovery *EtcdDiscoveryNode, endpoint *Endpoint, address *ChannelAddress, handle *ConnectionHandle) (errCode int32, accepted bool)`（或在 `ConnectorBase` 内维护绑定表并在绑定时置 `handle.MarkAccepted()`），仅当 `errCode == 0 && accepted` 时才调用 `endpoint.AddConnectionHandle(handle)`。
2. **网关匹配与 `Endpoint` 增量刷新**：
   - 当 `AtappDiscovery.Gateways` 非空时逐个遍历配置的网关；当 `Gateways` 为空时，由 `EtcdDiscoveryNode.NextIngressGateway()` 将 `Listen` 地址合成为网关项，**自动继承发布方自身的 `metadata.scope` 与非空 `metadata.namespace_name`**（每次轮询前先重置临时项，防止跨次累积规则）。
   - `AppInstance.MatchGateway(gw)`：空 `address` 直接返回 `false`；`match_scope` 非空时要求等于本机 `metadata.scope`；`match_hosts` 含非空项时要求至少一项等于本机 `hostname`；`match_namespaces` 含非空项时要求至少一项等于本机 `metadata.namespace_name`；`match_labels` 中键值均非空的项要求本机 `metadata.labels` 全部匹配。
   - `Endpoint.UpdateDiscovery(node)`：以 `(node.GetVersion(), app.GetInheritedLabelsHash())` 做快速幂等判断（版本全零时始终刷新；`Reload` 修改 `bus.inherited_labels` 后指纹变化亦会触发刷新）。命中更新且底层 `bus_node` 已存在对应 `atbus.Endpoint` 时，合并 `node.Metadata.Labels` 中名列 `inherited_labels` 的非空键值与匹配网关上的 `match_labels`，调用 `busEndpoint.UpdateSupportSchemes` / 隔离标签更新接口同步。
3. **`MutableEndpoint` 索引与冲突消解**：
   - 自环判定：`(id == 0 || id == app.GetId()) && (name == "" || name == app.GetAppName())`，满足时走 `ConnectorLoopback`（地址 `"loopback://..."`），立即 `SetReady()`。
   - ID/名称双索引冲突：若按 `id` 查到 `epA`，按 `name` 查到 `epB` 且 `epA != epB`，先调用 `RemoveEndpointByID(id)` 清理 `epA`，再采纳 `epB` 并将其重新挂入 `id` 索引。

### 6.2 `Endpoint` 排队、重试、唤醒与取消合同

严格对齐 `atapp_endpoint.cpp` 的每一条分支与返回码：

| 场景 | 精确行为与返回码 |
| --- | --- |
| `Endpoint` 处于 `closing` | `PushForwardMessage` 先检查 `closing_`：立即触发一次 `on_receive_forward_response(..., EN_ATBUS_ERR_CLOSING)` 并返回 `EN_ATBUS_ERR_CLOSING(-15)`。 |
| 正常 `Endpoint` 发送空 `data`（`len(data) == 0`） | 直接返回 `0`（成功），不分配序号、不入队、不回调。 |
| 无积压（`pendingQueue` 为空）且有 `Ready` 句柄 | 直接调用 `connector.OnSendForwardRequest`，回写 `*sequence`：若返回 `0` 则累加成功发送字节统计并返回 `0`；**仅当返回 `EN_ATBUS_ERR_ATNODE_NO_CONNECTION(-67)` 或 `EN_ATBUS_ERR_ATNODE_INVALID_ID(-66)` 时转入挂起队列**；其余非零错误触发失败响应回调并返回原错误码。 |
| 已有积压、无 `Ready` 句柄或遇到 `-66`/`-67` | 检查单 `Endpoint` 配额：`send_buffer_number > 0 && count + 1 > send_buffer_number` 或 `send_buffer_size > 0 && bytes + len(data) > send_buffer_size`（恰等于上限允许入队）时，触发 `EN_ATBUS_ERR_BUFF_LIMIT(-4)` 失败响应并返回 `-4`；否则深拷贝 `data` 与 `metadata`（`Clone()`），记录 `expiredTime = lastTickTime + message_timeout`，压入 FIFO 队尾，调用 `AddWaker(expiredTime)` 并返回 `0`。 |
| `RetryPendingMessages(now, maxCount)` | `maxCount <= 0` 视为无条数限制（`math.MaxInt`）。按 FIFO 循环处理队首：若有 `Ready` 句柄且未达 `maxCount`，即使当前已过 `expiredTime` 也优先尝试发送一次（成功则出队；失败则触发一次该错误码的失败响应并出队）；若无 `Ready` 句柄（或本轮预算耗尽），检查 `now >= front.expiredTime`，到期则触发 `EN_ATBUS_ERR_NODE_TIMEOUT(-211)` 并出队，未到期则停止循环。若退出时队列仍非空，按新队首 `expiredTime` 重新 `AddWaker`。 |
| `CancelPendingMessages()`（`Reset` / 销毁时） | 查找当前 `handle := GetReadyConnectionHandle()` 及其 `connector`：**若 `connector == nil`，直接清空队列并归零计数，不触发任何 `on_receive_forward_response` 回调**；仅当存在有效 `Ready` `connector` 时，才逐条触发 `EN_ATBUS_ERR_CLOSING(-15)` 后清空。 |
| 无句柄延迟 GC | 所有 `ConnectionHandle` 解绑后，设置 `gcTimepoint = now + endpoint_gc_timeout`（默认 `60s`）并注册 `EndpointWaker`；唤醒时若仍无句柄且已到 `gcTimepoint`，从 `App` 索引移除并销毁 `Endpoint`。 |

### 6.3 `ConnectorLoopback` 异步自发自收

- 注册协议 `"loopback"`，地址分类返回 `Duplex | LocalHost | LocalProcess`。
- `OnSendForwardRequest`：检查 `send_buffer_number` 与 `send_buffer_size` 配额（超限触发 `EN_ATBUS_ERR_BUFF_LIMIT` 失败响应并返回 `-4`），深拷贝 `data` 与 `metadata.Clone()` 入内部环形/链表队列后立即返回 `0`——**严禁在 `SendMessage` 调用栈内同步递归触发 `OnForwardRequest`**。
- `Process(endTick, maxLoopMessages)`：在 `App.processInternalEvents` 中按批执行（`maxLoopMessages <= 0` 取 `1000`，每批 `batch = max(16, maxLoopMessages/16)` 条后检查时钟是否到达 `endTick`），投递给 `App.TriggerEventOnForwardRequest`（`sender.DirectSourceID = app.GetId(), sender.ID = app.GetId()`）；若业务处理器返回 `< 0`，再触发 `App.TriggerEventOnForwardResponse` 回传该错误码。

### 6.4 `ConnectorAtbus` 拓扑决策树与重连状态机

`ConnectorAtbus` 注册 `mem`、`shm`、`unix`、`pipe`、`ipv4`、`ipv6`、`atcp`、`dns` 共 8 种 scheme，共享 `bus_node.GetTopologyRegistry()`：

1. **单地址可达性检查（`CheckAddressConnectable`）**：
   - 空地址、非双工地址（`mem://`、`shm://` 单工通道仅由 `libatbus` 内部协商作为数据面通道，不可发起初始控制连接）直接拒绝。
   - `IsLocalProcessAddress`（`mem:`）：要求 `peer.Hostname == selfHostname && peer.Pid == selfPid`。
   - `IsLocalHostAddress`（`shm:`、`unix:`、`pipe:`、`127.0.0.1`、`::1`）：要求 `peer.Hostname == selfHostname`。
2. **六类拓扑关系连接决策（`OnStartConnect` / `tryConnectTo`）**：
   - 去重缓存：同一目标节点多网关遍历时，缓存最近一次 `(lastConnectBusID, lastConnectHandle, lastConnectResult)`，避免首个网关返回非零未接管后对同一目标重复跑拓扑决策；在 `OnDiscoveryEvent`、`UpdateTopologyPeer`、`RemoveTopologyPeer` 时清空该缓存。
   - 按 `bus_node.GetTopologyRelation(targetBusID)` 分支：
     - `kSelf`：拒绝（由 `Loopback` 处理）。
     - `kImmediateUpstream`：若 `bus_node` 已连上父节点则直接绑定并置 `kReady`；否则挂起等待上游恢复并启动重连定时器。
     - `kTransitiveUpstream`（间接上游）：不直连目标，绑定至 `nextHopPeer`（本机直接上游 `proxy_bus_id`），级联跟随上游 `kReady` 状态。
     - `kImmediateDownstream`：下游只能被动连入本机，置等待被动连接状态；若 `bus_node.GetEndpoint(targetBusID)` 已存在且可用则直接置 `kReady`。
     - `kTransitiveDownstream`（间接下游）：绑定至直接下游 `nextHopPeer` 作为代理（`proxy_bus_id`）。
     - `kSameUpstreamPeer` / `kOtherUpstreamPeer` / `kInvalid`（未知拓扑）：
       - 调用 `TopologyRegistry.CheckPolicy(rule, selfData, targetPeer)` 判断策略是否允许直连（检查 `allow_direct_connection`、`require_same_upstream`、`require_same_process`、`require_same_host`、`match_label`）；
       - 允许直连且已有 Discovery 网关且 `CheckAddressConnectable` 通过 → 调用 `bus_node.Connect(addr)` 置 `kActiveConnection`（若单网关不可达则返回 `TRY_NEXT` 让外层尝试下一网关）；
       - 允许直连但暂无 Discovery 数据 → 置 `kWaitForDiscoveryToConnect` 并启动重连退避定时器；
       - 不允许直连但存在可用上游（如同上游兄弟禁直连走父节点转发）→ 绑定本机直接上游为 `proxy_bus_id`。
3. **代理解绑、级联状态与重连/拓扑丢失定时器**：
   - 每个句柄维护 `flags`（`kReady`、`kActiveConnection`、`kWaitForDiscoveryToConnect`、`kLostTopology`）、`proxyBusID`、`proxiedHandles set`、`reconnectRetryTimes`、`reconnectNextTimepoint`、`lostTopologyTimeout` 与唯一 `timerHandle`（新截止时间更早时替换旧定时器，更晚时跳过）。
   - **代理级联**：代理句柄变为 `kReady` 时，所有挂载在其 `proxiedHandles` 下的下游转发句柄同步置 `kReady`（唤醒各自 `Endpoint` 冲刷积压队列）；代理 `Unready` 时同步置 `Unready`；被动创建的纯代理句柄在 `proxiedHandles` 清空且自身无业务 `Endpoint` 引用时自动断开回收。
   - **拓扑变更与丢失恢复**：
     - `UpdateTopologyPeer`：上游改变或新拓扑到达时重新计算关系（切换新代理、由代理改直连或清除 `kLostTopology` 标志）；
     - `RemoveTopologyPeer`：置 `kLostTopology` 并设置 `now + 120s`（`lost_topology_timeout`）定时器；若超时前拓扑恢复则取消超时并继续服务，若超时仍未恢复则强制销毁句柄并清理 `Endpoint`（含原本 `kReady` 的句柄，对应 `CASE_TEST(atapp_topology_change, topology_lost_ready_handle_force_remove)`）。
   - **指数退避重连**：初始间隔 `8s`，每次失败翻倍至上限 `60s`；即使处于 `kWaitForDiscoveryToConnect` 仍未收到 Discovery，每次定时器触发亦累加 `reconnectRetryTimes`，超过 `reconnect_max_try_times`（默认 `5`）后移除句柄，使 `Endpoint` 挂起消息按超时/断连规则终结；连接成功后清零重试计数。
   - **调试与白盒测试接口**：在 Go 中直接导出 `HasLostTopologyFlag(busID)`、`GetConnectionHandleDebugInfo(busID)`、`SetHandleReadyByBusID(busID)`、`SetHandleUnreadyByBusID(busID)`（不受 C++ `NDEBUG` 宏限制），供全部拓扑与故障恢复单测直接断言内部状态。

---

## 7. 同名公开 API 映射总表

本节记录接口设计。Go 不支持函数重载，按以下规则将 C++ 重载族映射为语义完全一致的导出方法，同时**100% 保留现有 `AppImpl` 已公开的方法签名**不破坏主仓 `src/lobbysvr` 与 `src/component` 编译：

### 7.1 错误码 `ErrorType`（`types/atapp_error.go`）

整数值由 C++ atapp_conf.h 的 ATAPP_ERROR_TYPE 决定。完整列表见 [Go 错误码](../atframework/libatapp-go/types/atapp_error.go)。建总线失败为 -1101，发送失败为 -1102，未知拓扑为 -1104，无可用地址为 -1802，尝试下一个连接器为 -1804。

### 7.2 核心类型与方法对照表

| C++ 类 / 方法 | Go 导出类型 / 方法签名 | 行为一致性说明 |
| --- | --- | --- |
| `app::get_service_discovery_module()` | `app.GetServiceDiscoveryModule() *modules.ServiceDiscoveryModule` | 内置模块在 `CreateAppInstance` 时自动挂载于所有业务模块之前 |
| `app::get_global_discovery()` | `app.GetGlobalDiscovery() *etcdcli.EtcdDiscoverySet` | 模块未初始化时返回只读空实例，永不返回 `nil` |
| `app::get_discovery_node_by_id` / `by_name` | `app.GetDiscoveryNodeByID(id uint64)` / `GetDiscoveryNodeByName(name string)` | 委托 `GetGlobalDiscovery()` |
| `app::get_topology_registry` / `get_topology_peer` / `get_topology_relation` / `get_topology_policy_rule` | `app.GetTopologyRegistry()` / `GetTopologyPeer(id)` / `GetTopologyRelation(id)` (`(RelationType, TopologyPeer)`) / `GetTopologyPolicyRule()` | 与 `bus_node` 及 `ConnectorAtbus` 实时同步 |
| `app::add_connector<T>` / `get_address_type` / `listen` / `match_gateway` | AddConnector、GetAddressType、Listen、MatchGateway | 可注册自定义协议，内置 loopback 与 libatbus。Listen 返回 error。 |
| `app::get_endpoint` / `mutable_endpoint` / `remove_endpoint` | `app.GetEndpointByID(id)`、`GetEndpointByName(name)`、`MutableEndpoint(discovery)`、`RemoveEndpointByID(id)`、`RemoveEndpointByName(name)`、`RemoveEndpoint(ep)` | 保持 ID/名称双索引、网关筛选与 GC 唤醒行为一致 |
| `app::enable_fallback_to_atbus_connector` / `disable_*` / `is_*` | `app.EnableFallbackToAtbusConnector()`、`DisableFallbackToAtbusConnector()`、`IsFallbackToAtbusConnectorEnabled() bool` | 控制按数值 ID 发送未命中 Discovery 时是否回退直调 `bus_node.SendData` |
| `app::send_message(id/name/node, type, data, *seq, metadata)` | SendMessage、SendMessageByName 保留简写入口。SendMessageByIDWithOptions、SendMessageByNameWithOptions、SendMessageToNode 接收 *Message。 | Message 携带类型、数据、序号与 metadata。返回的 error 保留底层数值码。 |
| `app::send_message_by_consistent_hash`（`span`/`string`/`uint64`/`int64`，全局或指定 `set`） | SendMessageByConsistentHash 及 String、Uint64、Int64 变体 | 接收 key、*Message、metadata 筛选条件及发现集合。集合为 nil 时使用全局集合。 |
| `app::send_message_by_random` / `send_message_by_round_robin` | SendMessageByRandom、SendMessageByRoundRobin | 与一致性哈希入口共用 metadata 筛选和选定节点后的发送路径。 |
| `app::set_evt_on_forward_request` / `response` / `connected` / `disconnected` / `all_module_cleaned` / `add_evt_on_finally` | `SetEventOnForwardRequest`、`SetEventOnForwardResponse`、`SetEventOnAppConnected`、`SetEventOnAppDisconnected`、`SetEventOnAllModuleCleaned`、`AddEventOnFinally` | 完整传递 `MessageSender{DirectSourceID, ID, Name, Remote}` 与 `Message{Type, MessageSequence, Data, Metadata}` |
| `app::set_api_version` / `set_kind` / `set_group` / `set_metadata_name` / `set_MetadataNamespace` / `set_metadata_label` / `mutable_metadata` / `mutable_area` | 对应 `SetApiVersion`、`SetKind`、`SetGroup`、`SetMetadataName`、`SetMetadataNamespace`、`SetMetadataLabel`、`MutableMetadata`、`MutableArea` | 调用后自动置位 `ServiceDiscoveryModule` 的 `maybe_update_keepalive_discovery_metadata` / `area` 标记 |
| 内置 Custom Commands | `start`、`stop [--upgrade]`、`reload [--upgrade]`、`enable-discovery`、`disable-discovery`、`list-discovery [start] [end]`、`@OnError` | 响应总长超过 `bus.message_size`（预留 8 字节命令头）时按 C++ 截断并追加截断提示文案 |

---

## 8. Go 应用层生命周期集成与四维安全保障

### 8.1 单主协程事件泵与跨协程安全调度

现有 `atsf4g-go` 业务层使用 `AppInstance` 主循环驱动 `Module.Tick`，同时通过 `ants` 协程池（`PushAction`、`TaskManager`、`RouterManagerSet`）在后台 worker 协程处理异步 RPC 逻辑。为同时满足 **`libatbus-go` 单循环串行合同** 与 **业务协程自由调用 `SendMessage`/查询路由**，采用以下并发模型：

1. **主循环独占状态（Single-Owner Loop）**：
   - `bus_node.Proc/Poll`、`Endpoint` 表与挂起队列、`EndpointWaker`、`ConnectorLoopback`、`ConnectorAtbus`、`CustomTimer` 以及 `ServiceDiscoveryModule` 事件分发**全部且仅在 `AppInstance` 主循环协程内串行执行**，内部状态无需递归互斥锁，从根源消除锁顺序死锁。
2. **跨协程命令投递与重入防死锁**：
   - 主循环维护有界唤醒通道 `wakeupCh chan struct{}`（容量 `1`，非阻塞合并唤醒）与跨协程操作队列 `loopActorCh chan loopCommand`（容量可配，默认 `4096`）。
   - **严禁解析 `runtime.Stack` 猜测 goroutine ID**。主循环进入期间维护协程归属校验：所有由主循环触发的回调（`Module.Tick`、`OnForwardRequest`、`OnForwardResponse`、`OnDiscoveryEvent`、`OnTopologyEvent`、`CustomTimer`）均处于主循环执行期；外部协程（如 `ants` worker）调用 `SendMessage*`、`MutableEndpoint`、`Listen` 等写接口时，封装为同步/异步命令投递至 `loopActorCh` 并同时监听 `resultCh` 与 `shutdownDoneCh`；而主循环回调内重入调用（通过传入的调度上下文或主循环执行令牌识别）直接原地同步执行，**绝不向 `loopActorCh` 投递等待自己**。
3. **只读路由高频并发读取**：
   - 业务 worker 高频读取 `GetGlobalDiscovery().GetNodeByConsistentHash(...)` / `GetNodeByRoundRobin(...)` / `GetNodeByID(...)` 时，`EtcdDiscoverySet` 使用轻量非重入 `sync.RWMutex`（读多写少；缓存已构建完成时纯哈希/随机查找走 `RLock`，`RoundRobin` 游标使用 `atomic.Uint64` 原子递增；缓存未命中首次构建时升级为 `Lock` 双重检查）。**持锁期间严禁调用任何外部回调（如 `OnDestroy`）**——需触发销毁回调的对象先收集至栈上切片，解锁后再逐个调用。

### 8.2 两阶段优雅停机与初始化失败回滚（修复 `Stop()` 忙等缺陷）

1. **分离运行信号与生命周期结束信号**：
   - 废除在 `Stop()` 中直接取消 `appContext` 的做法。改用：
     - `stoppingCh chan struct{}`（`close` 一次表示进入停机阶段，置 `AppFlagStopping`）；
     - `closedCh chan struct{}`（所有模块 `Cleanup`、连接器销毁、`bus_node.Reset()` 全部完成后才取消最终 `appContext` 并 `close(closedCh)`）。
2. **停机阶段事件推进**：
   - 首次调用 `Stop()` 时，记录 `stopDeadline = now + GetStopTimeout()`（配置缺省 `10s`，零值兜底 `30s`），按模块**逆序**调用首轮 `Stop()`，并通过 `wakeupCh` 唤醒主循环。
   - 停机期间主循环按 `stop_interval`（默认 `256ms`）重置 `tickTimer`，同时继续 `select` 监听网络/etcd 完成事件（如 `/v3/kv/lease/revoke` 响应）、`bus_node` 事件与业务异步收尾任务（如 `RouterManagerSet` 落地保存），**空闲时正常阻塞休眠，CPU 占用为 0%**。
   - 当所有启用模块均已停止，或到达 `stopDeadline`（置 `AppFlagTimeout`，对仍未停止的模块调用 `Timeout()` 并强制标记禁用）后，按逆序执行 `Module.Cleanup()` → `Endpoint` 清理 → `Connector.Cleanup()` → `bus_node.Reset()` → `PID` 文件校验清理 → `OnAllModuleCleaned` → `OnFinally`（支持回调内继续追加收尾回调直至清空）→ 等待内部全部 HTTP/Watch 协程 `WaitGroup.Wait()`。
3. **初始化失败回滚（`initFailedCleanup`）**：
   - 对齐 C++ `app::init_failed_cleanup(initedModIdx, failedModIdx)`：若第 `k` 个模块 `Init` 返回错误，先写入 `startup-error-file`，在 `stop_timeout` 期限内对 `[0, k)` 已初始化模块执行 `Stop()`，对失败模块 `k` 执行 `InitFailedStop()`（可选扩展接口，默认委托 `Stop()`），循环推进事件直至完成或超时，最后逆序执行 `Cleanup()`，确保已申请的 etcd lease、监听端口、协程与文件句柄零残留。
4. **信号处理策略**：
   - Unix/Windows 下默认对齐 C++：`SIGTERM` 将 `upgrade_mode` 置为 `false` 并触发优雅 `Stop()`；提供 `AppOption` 允许本地开发模式可选开启 `SIGINT` 触发 `Stop()`，测试中通过注入信号通道验证。

### 8.3 死循环、资源泄露、线程安全与内存安全硬性检查表

| 安全维度 | 强制设计约束与防护措施 |
| --- | --- |
| **防死循环 / 防忙等** | 1. 所有 `time.Timer` 复用必须先 `if !t.Stop() { select { case <-t.C: default: } }` 排空通道后再 `Reset`，且空闲等待时长设最小正下界（`>= 1ms`），严禁 `Reset(0)` 死转。<br>2. `processInternalEvents`、`RetryPendingMessages`、`ConnectorLoopback.Process` 每轮均受 `endTick` 与 `loop_times`（默认 `1000`）双重上限约束，单轮未清空时留待下轮唤醒，保证 `Stop` 与心跳不被洪峰饿死。<br>3. 拓扑父节点链遍历维护 `visited` 计数上限（`<= peerCount + 1`），一致性哈希环遍历上限 `<= len(ring)`，配置表达式展开递归上限 `32`。 |
| **防资源泄露** | 1. 每个 etcd HTTP 请求与 `/v3/watch` 长流均绑定独立可取消 `context.Context`（父级为集群运行 `ctx`）；无论成功、失败或提前取消，均执行 `defer resp.Body.Close()`，短请求在关闭前 `io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))` 以复用连接；`EtcdCluster.Close()` 显式取消所有在途请求并调用 `transport.CloseIdleConnections()`。<br>2. 每个后台 HTTP/Watch 协程纳入 `EtcdCluster` 的 `sync.WaitGroup`，`Close(wait=true)` 与 `Cleanup()` 必须等待 `wg.Wait()` 归零。<br>3. 移除 `CreateAppInstance` 中的 `runtime.SetFinalizer` 生命周期钩子；订阅句柄（Up/Down、NodeEvent、TopologyEvent、Watcher）删除后立即置空闭包引用，防止闭包捕获大对象常驻堆内存。<br>4. 无连接句柄的 `Endpoint` 必挂入 `EndpointWaker` 在 `endpoint_gc_timeout` 到期后自动摘除。 |
| **线程安全（`-race` 零告警）** | 1. 订阅列表支持“回调内删除自身、删除其他订阅或新增订阅”：采用拷贝快照或槽位墓碑（`active bool`）机制，绝不在持有互斥锁时调用用户回调。<br>2. `EtcdDiscoveryNode` 采用不可变快照语义：同节点信息更新时构造新 `EtcdDiscoveryNode` 替换 `EtcdDiscoverySet` 中的指针（仅 `nodeVersion` 原子/锁保护单调更新，`ingressIndex` 使用 `atomic.Uint64` 轮转），业务协程长期持有旧 `*EtcdDiscoveryNode` 读取 `GetDiscoveryInfo()` 不会与后台更新发生数据竞争。 |
| **内存安全（防切片与 Proto 别名篡改）** | 1. `SendMessage*` 进入 `Endpoint` 挂起队列或 `ConnectorLoopback` 队列时，必须执行 `bytes.Clone(data)`，保证调用方复用或改写原 `[]byte` 缓冲区不影响待发数据。<br>2. `AtappMetadata` 入队或存入索引前执行 `meta.Clone()` 深拷贝；`GetSortedNodes` 返回切片副本或只读封装，外部修改切片不影响内部缓存。<br>3. Protobuf `map` 与 JSON 序列化不依赖 Go `map` 随机遍历顺序做相等性判断，相等性统一走字段级确定性比较函数。 |

---

## 9. 分阶段实施路线图

| 阶段 | 核心交付物 | 前置依赖与准出标准 |
| --- | --- | --- |
| **阶段 1：基线样本固化** | 在 `libatapp-go/testdata/` 固化 C++ 黄金参考向量：MurmurHash3 x64 128 向量、32 节点一致性哈希环八种模式输出、`atapp_discovery`/`atapp_topology_info` JSON 样本、配置加载键值清单与 C++ `CASE_TEST` 映射表（参考 `libatbus-go/tools/cpp_test_cases.tsv`）。 | 全部黄金样本由 C++ 参考代码确定性生成，禁止用 Go 自产自验。 |
| **阶段 2：协议同步与配置加载补齐** | 同步 `atapp_conf.proto` 并重新生成代码；移除废弃 `etcd.proto`；修复 `config.go` 5 处解析缺陷，补齐 `.conf`（INI）、多文档 YAML 与 `external` 加载；补齐 `App` 身份计算（`name`/`hash_code`/`identity`/`stateful_pod_index`）与缺失 CLI 参数；在 `libatapp-go/go.mod` 引入 `libatbus-go`。 | 通过 `atapp_configure_loader_test`（YAML/INI/Env/Expression）全部等价断言，`GOWORK=off` 独立测试通过。 |
| **阶段 3：主循环重构、连接器抽象、`Endpoint` 与 `Loopback`** | 修复 `Stop()` 忙等与 `stopTimeout`，落地单主协程事件泵、跨协程 `loopActorCh`、`initFailedCleanup` 与 `CustomTimer`；实现 `ConnectionHandle`、`ConnectorImpl`、`Endpoint`（挂起队列/重试/超时/GC/唤醒）与 `ConnectorLoopback`；打通 `App.SendMessage*` 本地自发自收。 | 无 etcd 环境下通过 `atapp_setup_test`、`atapp_connector_test`、`atapp_message_test`（loopback）及重入/并发停机/零忙等单测。 |
| **阶段 4：`etcdcli`、`EtcdModule` 与 `ServiceDiscoveryModule`** | 实现 `etcd_packer`、`HttpRequestExecutor`、`EtcdCluster`、`EtcdKeepalive`（含 `Deletor` 与 `DefaultChecker`）、`EtcdWatcher`、`EtcdDiscoveryNode`/`EtcdDiscoverySet`（含 Metadata 索引与一致性哈希环）、`EtcdModule`、`ServiceDiscoveryModule`（主/外部 Context 与快照合并）及 3 个内置发现自定义命令。 | Mock HTTP 与真实 etcd 双模式下通过 `atapp_etcd_packer_test`、`atapp_etcd_watcher_unit_test`、`atapp_etcd_cluster_test`、`atapp_etcd_module_unit_test`、`atapp_etcd_module_test`、`atapp_discovery_test` 全量对应测试。 |
| **阶段 5：`ConnectorAtbus` 拓扑管理与全路由发送** | 实现 `ConnectorAtbus` 六类拓扑关系决策、代理级联、指数退避重连、`lost_topology` 恢复/超时清理、`MatchGateway` 与 `inherited_labels` 同步；打通 `App.SendMessage*` 全套一致性哈希/随机/轮询/远程控制命令（`sendLastCommand`）。 | 通过 `atapp_direct_connect_test`、`atapp_downstream_send_test`、`atapp_upstream_forward_test`、`atapp_discovery_reconnect_test`、`atapp_error_recovery_test`、`atapp_topology_change_test` 全量对应测试。 |
| **阶段 6：双语言互操作与主仓业务联调** | C++ 与 Go 进程加载同一份配置文件接入同一 etcd 实例，验证双向注册发现、一致性哈希同键同选、直连/上游代理转发、热升级保租（`--upgrade`）与正常停机撤租；更新主仓引用并回归 `lobbysvr` 与 Helm 模板。 | `go test -race`、Go Fuzz、`go tool dev verify-standalone -test` 与 `go tool dev build -service lobbysvr` 全部通过，协程与句柄回到基线。 |

---

## 10. 完整单元测试、并发安全测试与互操作测试清单

所有单元测试置于 `atframework/libatapp-go` 对应包内，使用可控时钟（`FakeClock`）、可控 HTTP 桩（`httptest.Server` / 自定义 `HttpRequestExecutor`）和可控连接器，确保在无外部 etcd 的 CI 环境中 100% 确定性运行；当检测到环境变量 `ATAPP_UNIT_TEST_ETCD_HOST`（或默认 `http://127.0.0.1:12379` 可连通，进程级仅探测一次 `/health`）时，自动额外执行真实 etcd 集成用例。

### 10.1 C++ `CASE_TEST` 一对一移植覆盖表

| C++ 测试文件（用例数） | Go 目标测试文件 | 必须覆盖的用例与核心断言 |
| --- | --- | --- |
| `atapp_configure_loader_test.cpp` (6) | `config_test.go`, `config_ini_test.go` | `load_yaml`、`load_conf`、`load_environment`、`expression_expand_direct`（全部 28 组表达式边界）、`expression_yaml`、`expression_conf`；额外补充多文档 YAML、`atapp.config.external` 循环引用防护、`"3h"` 零纳秒污染、纯数字秒、十六进制数字、`TB`/`PB`/`KiB` 容量与 `yes`/`no`/`enable`/`disable` 布尔解析用例。 |
| `atapp_setup_test.cpp` (8) | `atapp_setup_test.go` | `timeout`、`init_failed_stop_cleanup_immediate`、`init_failed_stop_cleanup_async_done`、`init_failed_stop_cleanup_timeout`、CLI 表达式展开 3 组、`match_gateway_scope_namespace_labels`、`atbus_isolation_configure_mapping`。 |
| `atapp_etcd_packer_test.cpp` (7) | `etcdcli/etcd_packer_test.go` | `packer_key_value_pack_unpack`、`packer_response_header_pack_unpack`、`packer_key_range_prefix`（含空串、尾部 `0xff`、全 `0xff`）、`packer_key_range_exact`、`packer_base64_roundtrip`、`packer_unpack_int_formats`（JSON 数值与引号字符串双兼容、溢出保护）、`packer_parse_object_error`。 |
| `atapp_etcd_watcher_unit_test.cpp` (2) | `etcdcli/etcd_watcher_test.go` | `set_conf_from_protobuf_default_values`（断言空 proto 回退 `3600000ms`/`15000ms`/`180000ms`/`0`/`0`）、`set_conf_from_protobuf_custom_values`，并补充流式 JSON 分片粘包、空进度通知、单键探测不发快照、`compact_revision` 触发全量重同步。 |
| `atapp_etcd_cluster_test.cpp` (18) | `etcdcli/etcd_cluster_test.go` | 集群连接、`member/list` 自动发现、租约授予与续期、关闭撤租（`/v3/kv/lease/revoke`）、统计计数、Up/Down 事件立即触发与注销、Keepalive 设值/更新/租约重绑/`DefaultChecker` 冲突拒绝与同 `identity` 接管、`Deletor` 删后重加取消、Watcher 初始快照/`PUT`/`DELETE`/前缀范围/超时重连/revision 连续性、HTTP `401` 与 `code:16` 触发重认证、`/v3/auth/user/get` 定时续期。 |
| `atapp_etcd_module_unit_test.cpp` (39) | `modules/service_discovery_module_unit_test.go` | `atapp_area` 相等性全部 11 组、`topology_update_version` 升级/覆盖/混合/引用语义全部 10 组、`atapp_topology_equal` 全部 9 组（含忽略 `hostname`/`pid`/`identity`/`version`）、map 版本追踪 2 组、`etcd_data_version` 3 组、`generate_etcd_path` 4 组（`""`→`"/"`、补 `'/'`、保留 `'/'`、保留 `'\\'`）。 |
| `atapp_etcd_module_test.cpp` (25) | `modules/service_discovery_module_test.go` | 初始化与租约就绪、3 类 keepalive 路径与 3 类 watcher 前缀路径、拓扑注册、两类快照标志、双节点互相发现（按 ID 与按名称）、Discovery/Topology `kPut`/`kDelete` 回调触发顺序/移除/多订阅者、`stop_revoke_lease`、`upgrade` 模式保留租约、`tick_keepalive_updates`（运行时 `SetKind` 推送更新）、`multi_context_snapshot_isolation`、`diff_context_snapshot_isolation`、`external_discovery_mutual_with_self`、`external_discovery_cross_only` 及本节点拓扑 `kDelete` 防误删保护。 |
| `atapp_discovery_test.cpp` (13) | `etcdcli/etcd_discovery_test.go` | `metadata_filter`、`get_discovery_by_metadata`（含空规则 `MetadataIndexSize()==0` 与局部缓存保留）、`round_robin`、`lower_bound_normal`/`unique`/`compact`/`compact_unique`（完整核对 8 种 `SearchMode` 与 C++ 黄金向量）、`LowerBoundSortedNodes`/`UpperBoundSortedNodes` 比较器边界、版本更新与过期跳过、200 节点增删压测、`next_ingress_gateway` 轮询、`listen` 回退继承 `scope`/`namespace_name`、空集合全操作零崩溃。 |
| `atapp_connector_test.cpp` (1) & `atapp_message_test.cpp` (2) | `connectors/connector_test.go`, `atapp_message_test.go` | 全部 scheme 地址分类掩码、重复注册覆盖、自定义 Connector 接管/拒绝 `ConnectionHandle`、远端双节点收发消息、Loopback 自发自收（含回调内再次自发不递归）、空数据返回 `0`、缓冲区条数/字节数上限边界、`CancelPendingMessages` 有/无 Ready Connector 时的回调差异、修改发送方原 `[]byte` 不污染入队消息。 |
| `atapp_direct_connect_test.cpp` (12) | `connectors/direct_connect_test.go` | Discovery 就绪直连发送、缺省等待 Discovery 到达后冲刷积压、断线重连成功、指数退避间隔（`8s` 起）、重试超限失败、直连优先于上游转发（含等 Discovery 期间）、`scope` 隔离跳过与匹配连接、Discovery 版本更新刷新 `bus` 端点、`inherited_labels` 热重载触发刷新。 |
| `atapp_downstream_send_test.cpp` (4) | `connectors/downstream_send_test.go` | 下游未连入时挂起排队、已连入直发、超时前重连恢复发送、拓扑下线超时返回 `EN_ATBUS_ERR_NODE_TIMEOUT`。 |
| `atapp_upstream_forward_test.cpp` (8) | `connectors/upstream_forward_test.go` | 等上游 Discovery 后转发、已连接上游成功转发、目标不可达回包、上游重连后恢复、重试超限失败、超时清理下游挂起、拓扑离线挂起失败、运行期动态切换至新上游节点。 |
| `atapp_discovery_reconnect_test.cpp` (5) | `connectors/discovery_reconnect_test.go` | Discovery `DELETE` 后再 `PUT` 重连、缺失 Discovery 时重连次数照常累加、指数退避曲线、更早定时器替换旧定时器、更晚定时器跳过。 |
| `atapp_error_recovery_test.cpp` (5) | `connectors/error_recovery_test.go` | 发送失败触发重连恢复、代理 `Ready` 级联唤醒下游句柄、代理 `Unready` 级联冻结下游句柄、代理移除级联关闭下游及安全清理。 |
| `atapp_topology_change_test.cpp` (9) | `connectors/topology_change_test.go` | 切换未连接/已连接的新上游、新上游 Discovery 延迟到达与超时清理、`lost_topology` 超时前恢复、超时强制清理（含 `Ready` 句柄强制移除）、相同上游幂等无动作、新上游路径含代理级联。 |

### 10.2 Go 专项安全、Fuzz 与验证门禁命令

1. **Go 专项回归测试**：
   - **停机零忙等测试**：注册挂起 `Stop() (false, nil)` 的慢速模块，断言等待期间主循环 `Tick` 次数严格符合 `stop_timeout / stop_interval` 量级（而非数十万次空转），超时后准确调用 `Timeout()` 与 `Cleanup()`。
   - **回调重入与并发压测**：在 `OnForwardRequest`/`OnDiscoveryEvent`/`Module.Tick` 内同步调用 `SendMessage`、`RemoveOnNodeEvent`、`Reload`、`Stop`，同时由 32 个 `ants` worker 并发调用路由查询与 `SendMessage`，开启 `-race` 零告警通过。
   - **资源归零测试**：循环执行 50 次 `Init`（含中途注入失败）→ `Tick` → `Stop`，利用组件内部协程 `WaitGroup`、HTTP 连接跟踪钩子及订阅/端点/定时器计数断言全部回到 `0`。
   - **Fuzz 测试**：针对 `etcdcli.UnpackKeyValue`/`RangeEnd`、流式 Watch JSON 分片解码器、`ExpandExpression` 及一致性哈希环查询编写 `Fuzz*` 用例。
2. **交付验证命令**：
   - `atframework/libatapp-go` 目录独立验证：
     ```powershell
     $env:GOWORK = "off"
     go test -v -count=1 -timeout=5m ./...
     go test -race -count=1 -timeout=10m ./...
     go vet ./...
     go tool -modfile tools.mod atbuild lint
     ```
   - 仓库根目录联调门禁：
     ```powershell
     go tool dev verify-standalone -test
     go tool dev build -service lobbysvr
     go tool dev test
     go tool dev lint
     ```
