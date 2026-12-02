package consul

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sync"
)

// explicitTransport 应用显式配置并关联关闭，不构造业务 API、不解码、不重试。
type explicitTransport struct {
	base   *http.Transport // 唯一共享连接池
	config *Config         // 显式不可变配置
	ctx    context.Context // Client 生命周期
}

// RoundTrip 覆盖 SDK 可能从环境回填的作用域和 Token。
func (t *explicitTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(request.Context())
	stop := context.AfterFunc(t.ctx, func() { cancel(context.Cause(t.ctx)) })
	cleanup := func() { stop(); cancel(nil) }
	if cause := context.Cause(t.ctx); cause != nil {
		cancel(cause)
	}
	req := request.Clone(ctx)
	query := req.URL.Query()
	setExplicitQuery(query, "dc", t.config.Datacenter)
	setExplicitQuery(query, "ns", t.config.Namespace)
	setExplicitQuery(query, "partition", t.config.Partition)
	query.Del("namespace")
	req.URL.RawQuery = query.Encode()
	req.Header.Del("X-Consul-Token")
	if t.config.ACLToken != "" {
		req.Header.Set("X-Consul-Token", t.config.ACLToken)
	}
	req.Header.Del("Authorization")
	response, err := t.base.RoundTrip(req)
	if err != nil {
		cleanup()
		return nil, err
	}
	// SDK 读完响应体前不能取消 HTTP context。
	response.Body = &cleanupBody{ReadCloser: response.Body, cleanup: cleanup}
	return response, nil
}

// setExplicitQuery 的空值表示删除参数，不继承 SDK 配置。
func setExplicitQuery(query url.Values, key, value string) {
	query.Del(key)
	if value != "" {
		query.Set(key, value)
	}
}

// cleanupBody 在 SDK 关闭响应体时解除请求关联。
type cleanupBody struct {
	io.ReadCloser           // 原始响应体
	once          sync.Once // 保证重复关闭只清理一次
	cleanup       func()    // 解除 context 关联
}

// Close 关闭响应体并释放关联资源。
func (b *cleanupBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.cleanup)
	return err
}
