package consul

import (
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRequestTimeout = 5 * time.Second
	defaultWatchWaitTime  = 5 * time.Minute
	maxWatchWaitTime      = 10 * time.Minute
)

// Config 定义连接、作用域和请求配置。
// 构造时复制并 Clone TLSConfig，其引用对象仍须遵守 tls.Config 的不可变约定。
// Logger 按引用使用，其 Handler 必须支持并发调用。
type Config struct {
	Endpoint       string        // 固定 Agent 地址，支持 host:port 或 HTTP(S) origin，禁止用户认证和业务路径
	ACLToken       string        // ACL Token，空值表示不发送，不回填环境配置
	Datacenter     string        // 查询数据中心，空值使用 Agent 默认值，不改变注册和注销所作用的 Agent
	Namespace      string        // Enterprise 命名空间
	Partition      string        // Enterprise 分区
	ProxyURL       string        // HTTP(S) 代理地址，允许用户认证；空值禁用代理
	TLSConfig      *tls.Config   // Consul TLS 配置；裸地址据此选择协议，显式 HTTP 禁止非 nil TLSConfig
	RequestTimeout time.Duration // 普通请求超时，非正默认 5 秒，不限制 Watch
	Watch          WatchConfig   // 全部订阅共用的查询配置
	Logger         *slog.Logger  // 诊断日志，nil 表示不输出，不使用全局 Logger
}

// WatchConfig 定义单次长轮询参数。
type WatchConfig struct {
	QueryWaitTime time.Duration // 服务端单次等待，非正默认 5 分钟，最大 10 分钟
}

// normalize 复制配置并集中校验地址和超时。
func (c *Config) normalize() (*Config, *url.URL, *url.URL, error) {
	if c == nil {
		return nil, nil, nil, errors.New("consul: config is nil")
	}
	conf := *c
	endpoint, err := parseConfigURL(conf.Endpoint, false, conf.TLSConfig != nil)
	if err != nil {
		return nil, nil, nil, err
	}
	// 必须在生成默认 TLSConfig 前判断调用方是否显式提供 TLS。
	if endpoint.Scheme == "http" && conf.TLSConfig != nil {
		return nil, nil, nil, errors.New("consul: HTTP endpoint conflicts with TLSConfig")
	}
	var proxy *url.URL
	if strings.TrimSpace(conf.ProxyURL) != "" {
		proxy, err = parseConfigURL(conf.ProxyURL, true, false)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if conf.TLSConfig != nil {
		conf.TLSConfig = conf.TLSConfig.Clone()
	} else if endpoint.Scheme == "https" {
		conf.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	conf.Endpoint = endpoint.String()
	conf.ProxyURL = ""
	if proxy != nil {
		conf.ProxyURL = proxy.String()
	}
	if conf.RequestTimeout <= 0 {
		conf.RequestTimeout = defaultRequestTimeout
	}
	if conf.Watch.QueryWaitTime <= 0 {
		conf.Watch.QueryWaitTime = defaultWatchWaitTime
	}
	if conf.Watch.QueryWaitTime > maxWatchWaitTime {
		return nil, nil, nil, errors.New("consul: watch query wait time exceeds 10 minutes")
	}
	return &conf, endpoint, proxy, nil
}

// parseConfigURL 统一处理端点和代理，不回显可能包含密码的原始 URL。
func parseConfigURL(raw string, proxy bool, hasTLS bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !proxy && !strings.Contains(raw, "://") {
		scheme := "http"
		if hasTLS {
			scheme = "https"
		}
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("consul: invalid endpoint or proxy URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("consul: URL scheme must be HTTP or HTTPS")
	}
	if u.Hostname() == "" || u.Opaque != "" {
		return nil, errors.New("consul: URL host is required")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("consul: URL path is not supported")
	}
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, errors.New("consul: URL query and fragment are not supported")
	}
	if !proxy && u.User != nil {
		return nil, errors.New("consul: endpoint must not contain user information")
	}
	if strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return nil, errors.New("consul: IPv6 address must use brackets")
	}
	if strings.HasPrefix(u.Host, "[") {
		host := u.Hostname()
		if index := strings.LastIndexByte(host, '%'); index >= 0 {
			if index == len(host)-1 {
				return nil, errors.New("consul: IPv6 zone is empty")
			}
			host = host[:index]
		}
		if !strings.Contains(host, ":") || net.ParseIP(host) == nil {
			return nil, errors.New("consul: invalid IPv6 address")
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("consul: empty port")
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, errors.New("consul: invalid port")
		}
	}
	u.Path, u.RawPath = "", ""
	return u, nil
}
