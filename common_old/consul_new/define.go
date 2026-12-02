package consul

import consulapi "github.com/hashicorp/consul/api"

// Change 限定 Watch 交付的三种只读快照指针，不允许值类型或其他指针。
type Change interface {
	*KeyChange | *PrefixChange | *ServiceChange
}

// QueryMeta 为一次普通查询的元信息。
type QueryMeta struct {
	Index       uint64 // 查询索引，不等同于 KVPair.ModifyIndex
	FilterByACL bool   // 是否经过 ACL 过滤，为 true 时清单可能不完整
}

// KVList 为一次前缀查询结果，不保证结果顺序跨查询稳定。
type KVList struct {
	Pairs []*consulapi.KVPair // 全部可见匹配项，保留 SDK 顺序，允许 nil 切片及 nil 元素
	Meta  QueryMeta           // 查询元信息
}

// KeyChange 为单个 Key 的完整当前状态，首次成功查询也产生通知。
// Watch 交付的快照及所有嵌套数据只读，允许保留引用，与 SDK 查询结果及其他订阅者共享。
type KeyChange struct {
	Index  uint64            // 查询索引
	Exists bool              // 配置项是否存在
	Pair   *consulapi.KVPair // 不存在时为 nil，存在时 Value 允许为空
}

// PrefixChange 为前缀下全部可见配置的当前状态，不提供 ACL 过滤标记，不保证顺序稳定。
// Watch 交付的快照及所有嵌套数据只读，允许保留引用，与 SDK 查询结果及其他订阅者共享。
type PrefixChange struct {
	Index uint64              // 查询索引
	Pairs []*consulapi.KVPair // 全部可见匹配项，保留 SDK 顺序，允许 nil 切片及 nil 元素
}

// HealthCheck 为服务实例关联的健康检查结果。
type HealthCheck struct {
	ID        string // 检查 ID
	Name      string // 检查名称
	ServiceID string // 关联服务 ID
	Status    string // 当前健康状态
	Output    string // 诊断输出
}

// ServiceInstance 为发现的实例，不同数据中心或节点上可以存在相同 ID。
type ServiceInstance struct {
	ID         string            // 实例 ID
	Name       string            // 服务名称
	Node       string            // 所属节点
	Datacenter string            // 所属数据中心
	Endpoint   string            // host:port，支持 IPv6
	Tags       []string          // 服务标签，保留 SDK 顺序
	Metadata   map[string]string // 业务元数据
	Checks     []*HealthCheck    // 健康检查结果，保留 SDK 相对顺序
}

// ServiceQuery 定义服务发现条件，数据中心、命名空间及分区来自 Client 配置。
type ServiceQuery struct {
	Name        string   // 服务名称，不能为空
	Tags        []string // 同时匹配的标签，空切片表示不限制
	PassingOnly bool     // 只返回健康检查通过的实例
}

// ServiceList 为一次服务查询结果。
type ServiceList struct {
	Instances []*ServiceInstance // 全部可见匹配实例，保留 SDK 相对顺序，不保证顺序稳定
	Meta      QueryMeta          // 查询元信息
}

// ServiceChange 为全部可见匹配实例的当前状态，不提供 ACL 标记或增删改差分。
// Watch 交付的快照及所有嵌套数据只读，允许保留引用，可能被多个订阅者共享。
type ServiceChange struct {
	Index     uint64             // 查询索引
	Instances []*ServiceInstance // 全部可见匹配实例，保留 SDK 相对顺序，不保证顺序稳定
}
