package consul

import (
	"crypto/tls"
	"errors"
	"net/url"
	"strings"
	"time"
)

// Consul 连接配置
type ConsulConfig struct {
	Endpoint           string        // Consul agent 地址信息 host:port or http(s) origin
	ACLToken           string        // ACL Token
	Datacenter         string        // 查询数据中心
	Namespace          string        // 命名空间
	Partition          string        // 分区
	ProxyURL           string        // 代理地址
	TLSConfig          *tls.Config   // Consul tls 配置
	RequestTimeout     time.Duration // 服务请求超时 默认5秒
	WatchQueryWaitTime time.Duration // 服务端单次阻塞等待 默认5分钟
}

// parseURL 解析字符串为URL
func parseURL(raw string, isProxy, hasTLS bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !isProxy && strings.Contains(raw, "://") {
		scheme := "http"
		if hasTLS {
			scheme = "https"
		}
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if !isProxy && u.User != nil {
		return nil, errors.New("consul: ndpoint must not contain user information")
	}
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, errors.New("consul: URL query and fragment are not supported")
	}
	u.Path, u.RawPath = "", ""
	return u, nil
}
