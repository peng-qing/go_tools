package consul

import (
	"context"
	"errors"
	"maps"
	"net"
	"slices"
	"strconv"

	consulapi "github.com/hashicorp/consul/api"
)

// Register 向当前 Agent 注册，完整替换已有健康检查。
// 不启动后台维护，不修改调用方注册结构。
func (c *Client) Register(ctx context.Context, registration *consulapi.AgentServiceRegistration) error {
	if registration == nil || registration.Name == "" {
		return errors.New("consul: service registration and name are required")
	}
	if registration.Port < 0 || registration.Port > 65535 {
		return errors.New("consul: invalid service port")
	}
	copyRegistration := *registration
	copyRegistration.Namespace = c.config.Namespace
	copyRegistration.Partition = c.config.Partition
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	options := consulapi.ServiceRegisterOpts{ReplaceExistingChecks: true}
	err = c.api.Agent().ServiceRegisterOpts(&copyRegistration, options.WithContext(ctx))
	return c.requestError(ctx, err)
}

// Deregister 从当前 Agent 注销服务。
func (c *Client) Deregister(ctx context.Context, serviceID string) error {
	if serviceID == "" {
		return errors.New("consul: service ID is empty")
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	err = c.api.Agent().ServiceDeregisterOpts(serviceID, (&consulapi.QueryOptions{}).WithContext(ctx))
	return c.requestError(ctx, err)
}

// GetService 查询匹配名称及全部标签的可见实例。
func (c *Client) GetService(ctx context.Context, query *ServiceQuery) (*ServiceList, error) {
	query, err := copyServiceQuery(query)
	if err != nil {
		return nil, err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	entries, meta, err := c.api.Health().ServiceMultipleTags(query.Name, query.Tags, query.PassingOnly,
		(&consulapi.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return nil, c.requestError(ctx, err)
	}
	return &ServiceList{Instances: serviceInstances(entries), Meta: queryMeta(meta)}, nil
}

// copyServiceQuery 复制查询条件，不保留调用方的 Tags 切片。
func copyServiceQuery(query *ServiceQuery) (*ServiceQuery, error) {
	if query == nil || query.Name == "" {
		return nil, errors.New("consul: service query and name are required")
	}
	result := *query
	result.Tags = slices.Clone(query.Tags)
	return &result, nil
}

// serviceInstances 转换业务实例并保留 SDK 结果的相对顺序，不保证跨查询顺序稳定。
// 不修改 SDK 缓存，不跨节点按 ID 去重；跳过无法转换的 nil 实例和检查。
func serviceInstances(entries []*consulapi.ServiceEntry) []*ServiceInstance {
	result := make([]*ServiceInstance, 0, len(entries))
	for _, entry := range entries {
		if entry == nil || entry.Service == nil {
			continue
		}
		source := entry.Service
		instance := &ServiceInstance{
			ID: source.ID, Name: source.Service,
			Tags: slices.Clone(source.Tags), Metadata: maps.Clone(source.Meta),
			Checks: make([]*HealthCheck, 0, len(entry.Checks)),
		}
		address := source.Address
		if entry.Node != nil {
			instance.Node = entry.Node.Node
			instance.Datacenter = entry.Node.Datacenter
			if address == "" {
				address = entry.Node.Address
			}
		}
		instance.Endpoint = net.JoinHostPort(address, strconv.Itoa(source.Port))
		for _, check := range entry.Checks {
			if check == nil {
				continue
			}
			instance.Checks = append(instance.Checks, &HealthCheck{
				ID: check.CheckID, Name: check.Name, ServiceID: check.ServiceID,
				Status: check.Status, Output: check.Output,
			})
		}
		result = append(result, instance)
	}
	return result
}
