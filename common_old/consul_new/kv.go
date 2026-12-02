package consul

import (
	"context"
	"errors"
	"strings"

	consulapi "github.com/hashicorp/consul/api"
)

// validateKey 不清理或改写业务 Key。
func validateKey(key string, allowEmpty bool) error {
	if key == "" && !allowEmpty {
		return errors.New("consul: key or prefix is empty")
	}
	if strings.HasPrefix(key, "/") {
		return errors.New("consul: key or prefix must not start with '/'")
	}
	return nil
}

// Get 查询单个 Key，存在但内容为空不属于缺失。
func (c *Client) Get(ctx context.Context, key string) (*consulapi.KVPair, error) {
	if err := validateKey(key, false); err != nil {
		return nil, err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	pair, _, err := c.api.KV().Get(key, (&consulapi.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return nil, c.requestError(ctx, err)
	}
	if pair == nil {
		return nil, ErrNotFound
	}
	return pair, nil
}

// List 查询全部可见匹配项，允许空前缀。
func (c *Client) List(ctx context.Context, prefix string) (*KVList, error) {
	if err := validateKey(prefix, true); err != nil {
		return nil, err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	pairs, meta, err := c.api.KV().List(prefix, (&consulapi.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return nil, c.requestError(ctx, err)
	}
	return &KVList{Pairs: pairs, Meta: queryMeta(meta)}, nil
}

// Put 无条件写入，不自动重试。
func (c *Client) Put(ctx context.Context, key string, value []byte) error {
	if err := validateKey(key, false); err != nil {
		return err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	_, err = c.api.KV().Put(&consulapi.KVPair{Key: key, Value: value}, (&consulapi.WriteOptions{}).WithContext(ctx))
	return c.requestError(ctx, err)
}

// CAS 条件写入，ModifyIndex=0 仅创建缺失项，冲突返回 false,nil。
func (c *Client) CAS(ctx context.Context, pair consulapi.KVPair) (bool, error) {
	if err := validateKey(pair.Key, false); err != nil {
		return false, err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return false, err
	}
	defer cleanup()
	ok, _, err := c.api.KV().CAS(&pair, (&consulapi.WriteOptions{}).WithContext(ctx))
	return ok, c.requestError(ctx, err)
}

// Delete 删除单个 Key，不递归，不自动重试。
func (c *Client) Delete(ctx context.Context, key string) error {
	if err := validateKey(key, false); err != nil {
		return err
	}
	ctx, cleanup, err := c.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	_, err = c.api.KV().Delete(key, (&consulapi.WriteOptions{}).WithContext(ctx))
	return c.requestError(ctx, err)
}

// queryMeta 转换普通查询元信息。
func queryMeta(meta *consulapi.QueryMeta) QueryMeta {
	if meta == nil {
		return QueryMeta{}
	}
	return QueryMeta{Index: meta.LastIndex, FilterByACL: meta.ResultsFilteredByACLs}
}
