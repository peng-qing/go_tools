# Consul 基础组件

导入路径：`github.com/peng-qing/go_tools/common_old/consul_new`，包名为 `consul`。

```go
import consul "github.com/peng-qing/go_tools/common_old/consul_new"
```

## 能力与生命周期

- `KV`：Get/List/Put/CAS/Delete 和 WatchKey/WatchPrefix。
- `Registrar`：一次性 Register/Deregister，不维护 TTL，不定时重注册。
- `Discovery`：GetService 和 WatchService，不包含负载均衡。
- 同一 Client 内相同查询共享一个官方 Plan，所有查询共享唯一 SDK Client 和 HTTP 连接池。
- Key、Prefix 按完整目标匹配；Service 只按服务名共享，不跨类型或 Client 合并。查询 key 固定为 `key:目标`、`keyprefix:目标`、`service:名称`，不使用 JSON 或标签编码。
- `WatchService(ctx, serviceName, handler)` 仅接收服务名，由 Consul 筛选 passing 实例，不限制 Tags。一次性 `GetService(ctx, *ServiceQuery)` 仍支持 Tags、PassingOnly。
- 共享查询保存不可变的最近成功快照，每个订阅有独立串行 worker、容量 1 的唤醒信号和 `pending any`（保存具体 Change 指针） 最新待处理值，不使用本地发布序号。
- `handle.ID()` 返回 Client 内唯一的订阅 ID；三类监听共用 ID 空间，从 1 开始且不复用，不保证跨 Client 唯一。ID 只标识订阅者，不代表共享 Plan、Consul Index 或事件顺序。
- 慢订阅者只消费尚未处理的最新状态，不积压历史队列、不阻塞其他订阅或 Plan。
- 新订阅可以立即消费缓存；缓存不是加入时重新向 Consul 确认的状态，也可能被更新状态合并。
- 最后一个订阅离开后立即将共享查询标记为停止、移出 map 并请求停止 Plan；新订阅直接创建新 Plan，不等待旧 Plan 完全退出。
- 同查询只维护一个有效 Plan，允许旧 Plan 退出过程与新 Plan 短暂重叠；旧查询不再发布通知，退出清理按对象身份检查，不能误删新查询。
- Watch 异步返回 `*WatchHandle`；成功仅表示创建完成，不代表首次查询成功。
- handler 同订阅串行、不同订阅并发，共享同一份只读快照，不再逐订阅复制。
- handler 可以保留快照引用，但不得修改其字段以及嵌套切片、map、字节数据和对象；需要修改时自行复制。Go 类型系统不强制只读，调用方必须遵守约定。
- 组件发布后不再修改快照，后续更新创建新快照，不覆盖旧对象。普通 Get/List/GetService 返回值不受此只读约定影响。
- `handle.Stop()` 幂等地直接移除当前订阅并取消其 context（ErrWatchStopped），不等待业务回调；返回后订阅已从管理器注销。Done/Wait 仍等当前回调真正退出。
- `handle.Wait()` 只等待当前订阅及其同步回调退出，不等待共享 Plan；允许并发调用，禁止在自己的 handler 中等待。
- Stop、context 取消、handler 错误或 panic 只影响当前订阅；仍有其他订阅者时共享 Plan 继续运行。
- `Client.Close()` 取消请求和订阅，不等待回调、不注销服务。
- 正常退出时先停止监听，显式 Deregister，再 Close，最后按需 Wait。
- handler 可能在 Watch 创建方法返回前就执行；不要在无同步的闭包中读取尚未赋值的句柄。回调内可通过预先创建的 context 取消自己。

## 内部职责

- `Client` 持有共享 SDK/HTTP 资源和普通请求生命周期，对外提供 Watch 入口并委托私有 `watchManager`。
- `watchManager` 集中管理共享查询、活动订阅、订阅加入/脱离、快照发布及整体关闭，不持有整个 Client，也不对业务暴露。
- 非泛型 `sharedQuery` 保存独立 Plan、`latest any`、按订阅 ID 索引的集合及停止状态；`subscription` 保存独立 context、`pending any`（保存具体 Change 指针）、串行消费和完成通知。
- manager 只维护 `queries`，每个共享查询拥有自己的订阅者集合，不再维护第二份全局订阅表。已注销但回调仍在运行的订阅由自己的 worker 收尾，不阻塞新订阅。
- 生命周期围绕添加、统一移除和整体关闭组织。显式 Stop 直接移除；调用方 context 取消、handler 错误或 panic 接入同一移除逻辑，不再依靠取消回调间接完成显式 Stop。
- 公开回调使用 `WatchHandler[T Change]`，T 为 `*KeyChange`、`*PrefixChange` 或 `*ServiceChange`，无需调用方做类型断言；`Handler[T]` 作为函数类型别名兼容原有写法。
- `decodeWatchSnapshot[T]` 按目标类型解码 SDK 结果：nil Key 代表缺失，nil Prefix/Service 代表空结果，错类型明确报错。服务结果实际转换为 ServiceInstance。
- 删除私有三字段联合快照；manager 的 any 只保存已解码的非 nil Change 指针，`adaptWatchSnapshotHandler[T]` 在交付边界检查目标类型和 typed nil 后调用业务回调。
- KV 结果直接引用 SDK 返回的 KVPair、Value 和切片，不执行 clonePair/clonePairs。Watch 只读契约同时保护 SDK 的变化比较缓存，不能修改原始数据。
- Service 结果转换成 ServiceInstance，保留返回顺序；worker 取走并清空 pending，直接交付共享快照，不做逐订阅深复制。
- manager 的同一把锁保护查询状态和订阅关系；锁内不执行业务回调、日志输出或等待 Plan 退出。
- `watcher.go` 保留公开 Watch 方法、WatchHandle 和查询规范化；`watch_snapshot.go` 集中 SDK 数据转换及只读快照交付；`watch_manager.go` 实现内部协调，不新增公共管理 API。

## 配置

裸 Endpoint 根据 TLSConfig 是否存在补 HTTP/HTTPS；显式 HTTP 禁止同时提供 TLSConfig。HTTPS 且 TLSConfig=nil 使用系统根证书。Endpoint 禁止认证信息；ProxyURL 允许认证，空值禁用环境代理。

普通请求默认超时 5 秒。Watch.QueryWaitTime 默认 5 分钟，上限 10 分钟。共享 HTTP 超时覆盖长轮询等待、服务端抖动和余量，不把普通请求超时施加到整个订阅。

SDK v1.35.0 在构造时会读取默认环境配置。内部非空占位 Token 阻止环境 TokenFile 读取；请求出口覆盖 Token/DC/Namespace/Partition，包括显式空值。实际请求使用显式配置，不修改进程环境、不使用私有 SDK 字段。应用不要在构造期间并发改写 Consul 环境变量。

## 结果语义

- Get 缺失返回 ErrNotFound；WatchKey 缺失交付 Exists=false、Pair=nil。
- CAS 冲突 false,nil；ModifyIndex=0 仅创建缺失项。
- Change 是完整当前状态，不是增量操作日志，不保证观察每个中间版本。
- 结果保持 Consul 返回顺序，不额外排序 KV、服务实例、Tags 或 Checks，也不承诺跨次查询顺序稳定。业务若需排序 Watch 结果，先自行复制相应切片。
- KV 列表不主动过滤 nil 元素，空结果可能是 nil 切片，使用 len 判断是否为空。Watch 不再接受逐订阅 Tags/PassingOnly，不在本地实现服务筛选。
- 普通 List/GetService 保留 ACL 标记，官方 Watch 只提供索引。
- 空服务结果为成功，服务地址为空回退节点地址，实例不跨节点按 ID 去重。
- 注册完整替换健康检查，Namespace/Partition 使用 Client 配置。
- 写操作不自动重试；Watch 查询错误交由官方 Plan 重试。
- handler 返回错误或 panic 只终止当前订阅，Wait 返回首次生效的取消原因。

## 日志

Logger 使用显式 slog.Logger，不使用全局日志。查询错误包装仅记录类别、HTTP 状态和恢复事件，不输出原始 URL、响应体、Token 或配置内容；不改写 SDK 重试策略。完整业务终止错误由 Wait 返回。自定义日志 Handler 应并发安全且及时返回。

## 服务发现接口

```go
// 持续监听：同 Client 同服务共享唯一 Plan，无标签限制，只返回 passing 实例。
handle, err := client.WatchService(ctx, "gateway", func(ctx context.Context, change *consul.ServiceChange) error {
    // 只读消费 change.Instances。
    return nil
})

// 一次查询：保留显式过滤能力，不创建 Plan。
result, err := client.GetService(ctx, &consul.ServiceQuery{
    Name: "gateway", Tags: []string{"production"}, PassingOnly: true,
})
```

旧的 `WatchService(ctx, query, handler)` 需要改为传服务名，属于接口收缩；若依赖逐订阅过滤，不应静默改为等价行为，需重新确认业务用途。GetService 的过滤参数不影响 WatchService。

## 验证命令

```sh
go test ./common_old/consul_new -count=1
go test -race ./common_old/consul_new -count=3
go vet ./common_old/consul_new
```

测试使用本机 httptest 服务和代理，不连接真实 Consul。
