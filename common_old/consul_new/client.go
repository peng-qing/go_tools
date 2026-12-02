package consul

import (
	"context"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	consulapi "github.com/hashicorp/consul/api"
)

var (
	_ KV        = (*Client)(nil)
	_ Registrar = (*Client)(nil)
	_ Discovery = (*Client)(nil)
)

// Client 提供 KV、注册和发现能力，必须通过 NewClient 创建，不可复制。
// 配置构造后不可变，公开方法可以并发调用。
type Client struct {
	api          *consulapi.Client       // 唯一 SDK Client
	transport    *http.Transport         // 自有共享连接池
	config       *Config                 // 复制后的不可变配置
	ctx          context.Context         // Client 生命周期
	cancel       context.CancelCauseFunc // 发布关闭原因
	closeOnce    sync.Once               // 保证关闭幂等
	watchManager *watchManager           // 私有共享查询和订阅管理
}

// NewClient 校验并复制配置，不访问远端，不注册服务，不创建订阅。
func NewClient(config *Config) (*Client, error) {
	conf, endpoint, proxy, err := config.normalize()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		TLSClientConfig:       conf.TLSConfig,
	}
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	wait := conf.Watch.QueryWaitTime
	timeout := wait + wait/16 + 5*time.Second
	if timeout < conf.RequestTimeout {
		timeout = conf.RequestTimeout
	}
	httpClient := &http.Client{
		Transport:     &explicitTransport{base: transport, config: conf, ctx: ctx},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// SDK v1.35.0 会回填环境 Token/TokenFile。非空且不同于环境 Token
	// 的占位值阻止读取环境 TokenFile，实际 Token 在请求出口设置。
	// 应用不得在构造期间并发改写 Consul 环境变量。
	token := "go-tools-explicit-token"
	for token == os.Getenv(consulapi.HTTPTokenEnvName) {
		token += "-"
	}
	api, err := consulapi.NewClient(&consulapi.Config{
		Address: endpoint.Host, Scheme: endpoint.Scheme,
		Datacenter: conf.Datacenter, Namespace: conf.Namespace, Partition: conf.Partition,
		Token: token, Transport: transport, HttpClient: httpClient,
		WaitTime: conf.Watch.QueryWaitTime,
	})
	if err != nil {
		cancel(err)
		transport.CloseIdleConnections()
		return nil, err
	}
	return &Client{api: api, transport: transport, config: conf, ctx: ctx, cancel: cancel,
		watchManager: newWatchManager(ctx, api, conf.Logger)}, nil
}

// Close 并发安全且幂等，拒绝新操作，取消请求和订阅，释放空闲连接。
// 不等待业务回调，不注销服务；通过对应 WatchHandle.Wait 等待完全退出。
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.cancel(ErrClosed)
		c.watchManager.close()
		c.transport.CloseIdleConnections()
	})
	return nil
}

// requestContext 关联普通请求的调用方、超时和 Client 关闭。
func (c *Client) requestContext(parent context.Context) (context.Context, func(), error) {
	if parent == nil {
		parent = context.Background()
	}
	if cause := context.Cause(c.ctx); cause != nil {
		return nil, nil, cause
	}
	if cause := context.Cause(parent); cause != nil {
		return nil, nil, cause
	}
	timeoutCtx, timeoutCancel := context.WithTimeout(parent, c.config.RequestTimeout)
	ctx, cancel := context.WithCancelCause(timeoutCtx)
	stop := context.AfterFunc(c.ctx, func() { cancel(context.Cause(c.ctx)) })
	if cause := context.Cause(c.ctx); cause != nil {
		cancel(cause)
	}
	return ctx, func() { stop(); cancel(nil); timeoutCancel() }, nil
}

// requestError 优先返回已生效的取消原因，其他错误保留 SDK 错误链。
func (c *Client) requestError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if cause := context.Cause(c.ctx); cause != nil {
		return cause
	}
	return err
}
