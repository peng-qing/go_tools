package consul

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	consulapi "github.com/hashicorp/consul/api"
)

const testDeadline = 5 * time.Second

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testDeadline):
		t.Fatal("timed out waiting for test event")
		var zero T
		return zero
	}
}

func testClient(t *testing.T, conf *Config) *Client {
	t.Helper()
	c, err := NewClient(conf)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return c
}

func replyJSON(w http.ResponseWriter, index uint64, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Consul-Index", fmt.Sprint(index))
	w.Header().Set("X-Consul-LastContact", "0")
	w.Header().Set("X-Consul-KnownLeader", "true")
	_ = json.NewEncoder(w).Encode(body)
}

func TestKVHTTP(t *testing.T) {
	type request struct {
		Method, Path, Body string
		Query              url.Values
	}
	requests := make(chan request, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		requests <- request{r.Method, r.URL.Path, string(b), r.URL.Query()}
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/kv/missing":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "GET" && r.URL.Query().Has("recurse"):
			w.Header().Set("X-Consul-Results-Filtered-By-ACLs", "true")
			replyJSON(w, 42, consulapi.KVPairs{&consulapi.KVPair{Key: "p/z", Value: []byte("z")}, &consulapi.KVPair{Key: "p/a", Value: []byte("a")}})
		case r.Method == "GET":
			replyJSON(w, 9, consulapi.KVPairs{&consulapi.KVPair{Key: "empty", Value: []byte{}}})
		case r.URL.Query().Has("cas"):
			_, _ = io.WriteString(w, fmt.Sprint(r.URL.Query().Get("cas") == "0"))
		default:
			_, _ = io.WriteString(w, "true")
		}
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	if p, err := c.Get(nil, "missing"); p != nil || !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing Get = %v, %v", p, err)
	}
	receive(t, requests)
	if p, err := c.Get(context.Background(), "empty"); err != nil || p == nil || len(p.Value) != 0 {
		t.Fatalf("empty Get = %v, %v", p, err)
	}
	receive(t, requests)
	snapshot, err := c.List(nil, "p/")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Pairs) != 2 || snapshot.Pairs[0].Key != "p/z" || snapshot.Pairs[1].Key != "p/a" || snapshot.Meta.Index != 42 || !snapshot.Meta.FilterByACL {
		t.Fatalf("List = %+v", snapshot)
	}
	if req := receive(t, requests); !req.Query.Has("recurse") {
		t.Fatalf("List did not recurse: %+v", req)
	}
	value := []byte{0, 1, 255, '\n'}
	if err := c.Put(nil, "p/raw", value); err != nil {
		t.Fatal(err)
	}
	if req := receive(t, requests); req.Method != "PUT" || req.Path != "/v1/kv/p/raw" || req.Body != string(value) || req.Query.Has("cas") {
		t.Fatalf("Put = %+v", req)
	}
	for _, index := range []uint64{0, 99} {
		pair := consulapi.KVPair{Key: "p/cas", Value: []byte("new"), ModifyIndex: index, Flags: 7}
		ok, err := c.CAS(nil, pair)
		if err != nil || ok != (index == 0) {
			t.Fatalf("CAS(%d) = %v, %v", index, ok, err)
		}
		if req := receive(t, requests); req.Query.Get("cas") != fmt.Sprint(index) || req.Query.Get("flags") != "7" || req.Body != "new" {
			t.Fatalf("CAS request = %+v", req)
		}
		if pair.ModifyIndex != index || string(pair.Value) != "new" {
			t.Fatal("CAS mutated input")
		}
	}
	if err := c.Delete(nil, "missing"); err != nil {
		t.Fatal(err)
	}
	if req := receive(t, requests); req.Method != "DELETE" || req.Query.Has("recurse") {
		t.Fatalf("Delete = %+v", req)
	}
	for _, key := range []string{"", "/bad"} {
		if _, err := c.Get(nil, key); err == nil {
			t.Errorf("Get accepted %q", key)
		}
		if err := c.Put(nil, key, nil); err == nil {
			t.Errorf("Put accepted %q", key)
		}
		if _, err := c.CAS(nil, consulapi.KVPair{Key: key}); err == nil {
			t.Errorf("CAS accepted %q", key)
		}
		if err := c.Delete(nil, key); err == nil {
			t.Errorf("Delete accepted %q", key)
		}
	}
	if _, err := c.List(nil, "/bad"); err == nil {
		t.Fatal("List accepted leading slash")
	}
}

func TestRegisterScopeAndReplacement(t *testing.T) {
	type registrationRequest struct {
		Registration consulapi.AgentServiceRegistration
		Query        url.Values
		Path         string
	}
	requests := make(chan registrationRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reg consulapi.AgentServiceRegistration
		if strings.HasSuffix(r.URL.Path, "/register") {
			if err := json.NewDecoder(r.Body).Decode(&reg); err != nil {
				t.Errorf("decode registration: %v", err)
			}
		}
		requests <- registrationRequest{reg, r.URL.Query(), r.URL.Path}
		_, _ = io.WriteString(w, "true")
	}))
	t.Cleanup(server.Close)
	for _, scope := range []string{"", "explicit"} {
		c := testClient(t, &Config{Endpoint: server.URL, Namespace: scope, Partition: scope})
		reg := &consulapi.AgentServiceRegistration{Name: "svc", ID: "id", Namespace: "caller-ns", Partition: "caller-part", Check: &consulapi.AgentServiceCheck{TTL: "10s"}}
		if err := c.Register(nil, reg); err != nil {
			t.Fatal(err)
		}
		req := receive(t, requests)
		if req.Registration.Namespace != scope || req.Registration.Partition != scope || !req.Query.Has("replace-existing-checks") {
			t.Fatalf("registration = %+v", req)
		}
		if req.Query.Get("ns") != scope || req.Query.Get("partition") != scope {
			t.Fatalf("registration scope query = %v", req.Query)
		}
		if reg.Namespace != "caller-ns" || reg.Partition != "caller-part" || reg.Check.TTL != "10s" {
			t.Fatal("Register mutated caller registration")
		}
		if err := c.Deregister(nil, "id"); err != nil {
			t.Fatal(err)
		}
		if req := receive(t, requests); req.Path != "/v1/agent/service/deregister/id" {
			t.Fatalf("Deregister path = %s", req.Path)
		}
	}
}

func TestGetServiceHTTP(t *testing.T) {
	requests := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Query()
		if r.URL.Path != "/v1/health/service/web" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("X-Consul-Results-Filtered-By-ACLs", "true")
		entries := []*consulapi.ServiceEntry{
			{Node: &consulapi.Node{Node: "node-b", Address: "2001:db8::2", Datacenter: "dc2"}, Service: &consulapi.AgentService{ID: "same", Service: "web", Port: 81, Tags: []string{"z", "a"}, Meta: map[string]string{"k": "v"}}, Checks: consulapi.HealthChecks{&consulapi.HealthCheck{CheckID: "b", Status: "passing"}, &consulapi.HealthCheck{CheckID: "a", Status: "passing"}}},
			{Node: &consulapi.Node{Node: "node-a", Address: "127.0.0.1", Datacenter: "dc2"}, Service: &consulapi.AgentService{ID: "same", Service: "web", Address: "2001:db8::1", Port: 80}},
		}
		replyJSON(w, 88, entries)
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL, Datacenter: "dc2"})
	snapshot, err := c.GetService(nil, &ServiceQuery{Name: "web", Tags: []string{"blue", "v2"}, PassingOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	q := receive(t, requests)
	if !reflect.DeepEqual(q["tag"], []string{"blue", "v2"}) || !q.Has("passing") || q.Get("dc") != "dc2" {
		t.Fatalf("query = %v", q)
	}
	if snapshot.Meta.Index != 88 || !snapshot.Meta.FilterByACL || len(snapshot.Instances) != 2 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Instances[0].Endpoint != "[2001:db8::2]:81" || snapshot.Instances[1].Endpoint != "[2001:db8::1]:80" {
		t.Fatalf("IPv6 endpoints/source order = %+v, %+v", snapshot.Instances[0], snapshot.Instances[1])
	}
	if !reflect.DeepEqual(snapshot.Instances[0].Tags, []string{"z", "a"}) || snapshot.Instances[0].Checks[0].ID != "b" || snapshot.Instances[0].Checks[1].ID != "a" {
		t.Fatal("tags/checks did not preserve SDK order")
	}
}

func TestEnvironmentIsolation(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("file-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	var proxyCalls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		http.Error(w, "unexpected environment proxy", 502)
	}))
	defer proxy.Close()
	env := map[string]string{
		"CONSUL_HTTP_ADDR": "https://invalid.invalid:1", "CONSUL_HTTP_TOKEN": "environment-secret", "CONSUL_NAMESPACE": "environment-ns", "CONSUL_PARTITION": "environment-partition",
		"CONSUL_DATACENTER": "environment-dc", "CONSUL_HTTP_AUTH": "environment:password", "CONSUL_HTTP_SSL": "true", "CONSUL_HTTP_SSL_VERIFY": "false",
		"CONSUL_CACERT": "/nonexistent/ca.pem", "CONSUL_CAPATH": "/nonexistent/ca", "CONSUL_CLIENT_CERT": "/nonexistent/cert.pem", "CONSUL_CLIENT_KEY": "/nonexistent/key.pem",
		"CONSUL_TLS_SERVER_NAME": "environment.invalid", "HTTP_PROXY": proxy.URL, "HTTPS_PROXY": proxy.URL, "ALL_PROXY": proxy.URL, "NO_PROXY": "",
		"http_proxy": proxy.URL, "https_proxy": proxy.URL, "all_proxy": proxy.URL, "no_proxy": "",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	type seen struct {
		Token, Authorization string
		Query                url.Values
	}
	requests := make(chan seen, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- seen{r.Header.Get("X-Consul-Token"), r.Header.Get("Authorization"), r.URL.Query()}
		replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "k"}})
	}))
	t.Cleanup(server.Close)
	for _, file := range []string{tokenFile, filepath.Join(t.TempDir(), "missing-token")} {
		t.Setenv("CONSUL_HTTP_TOKEN_FILE", file)
		for _, explicit := range []bool{false, true} {
			conf := &Config{Endpoint: server.URL}
			if explicit {
				conf.ACLToken = "explicit-token"
				conf.Namespace = "explicit-ns"
				conf.Partition = "explicit-partition"
				conf.Datacenter = "explicit-dc"
			}
			c := testClient(t, conf)
			if _, err := c.Get(nil, "k"); err != nil {
				t.Fatalf("Get (token file %q): %v", file, err)
			}
			got := receive(t, requests)
			if got.Token != conf.ACLToken || got.Authorization != "" || got.Query.Get("ns") != conf.Namespace || got.Query.Get("partition") != conf.Partition || got.Query.Get("dc") != conf.Datacenter {
				t.Fatalf("environment leaked: %+v", got)
			}
			if tc := c.transport.TLSClientConfig; tc != nil && (tc.ServerName != "" || tc.InsecureSkipVerify || len(tc.Certificates) != 0 || tc.RootCAs != nil) {
				t.Fatal("environment TLS configuration leaked into HTTP transport")
			}
			_ = c.Close()
		}
	}
	if proxyCalls.Load() != 0 {
		t.Fatal("environment proxy was used")
	}
}

func TestEndpointProxyTLSValidation(t *testing.T) {
	tests := []struct {
		name, endpoint, proxy string
		tls                   bool
		valid                 bool
		scheme                string
	}{
		{"bare", "127.0.0.1:8500", "", false, true, "http"}, {"bare-tls", "localhost:8501", "", true, true, "https"},
		{"http", "http://localhost:8500/", "", false, true, "http"}, {"https", "https://localhost:8501", "", false, true, "https"},
		{"ipv6", "[::1]:8500", "", false, true, "http"}, {"proxy-auth", "http://localhost:8500", "http://user:secret@localhost:8888/", false, true, "http"},
		{"tls-proxy", "https://localhost:8501", "https://localhost:8888", true, true, "https"},
		{"conflict", "http://localhost:8500", "", true, false, ""}, {"empty", "", "", false, false, ""},
		{"endpoint-auth", "http://user:secret@localhost:8500", "", false, false, ""}, {"path", "http://localhost/api", "", false, false, ""},
		{"query", "http://localhost/?x=y", "", false, false, ""}, {"fragment", "http://localhost/#", "", false, false, ""},
		{"scheme", "ftp://localhost", "", false, false, ""}, {"port", "localhost:65536", "", false, false, ""}, {"empty-port", "localhost:", "", false, false, ""},
		{"proxy-bare", "localhost:8500", "localhost:8888", false, false, ""}, {"proxy-path", "localhost:8500", "http://localhost:8888/path", false, false, ""},
		{"proxy-query", "localhost:8500", "http://localhost:8888?x=y", false, false, ""}, {"proxy-socks", "localhost:8500", "socks5://localhost:8888", false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conf := &Config{Endpoint: tt.endpoint, ProxyURL: tt.proxy}
			if tt.tls {
				conf.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
			}
			c, err := NewClient(conf)
			if !tt.valid {
				if err == nil {
					_ = c.Close()
					t.Fatal("accepted invalid config")
				}
				if strings.Contains(err.Error(), "secret") {
					t.Fatal("error exposes proxy credentials")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if !strings.HasPrefix(c.config.Endpoint, tt.scheme+"://") {
				t.Fatalf("endpoint = %s", c.config.Endpoint)
			}
			if c.config.RequestTimeout != defaultRequestTimeout || c.config.Watch.QueryWaitTime != defaultWatchWaitTime {
				t.Fatal("missing timeout defaults")
			}
			if conf.TLSConfig != nil && c.config.TLSConfig == conf.TLSConfig {
				t.Fatal("TLS config was not cloned")
			}
		})
	}
	if _, err := NewClient(nil); err == nil {
		t.Fatal("accepted nil config")
	}
	if _, err := NewClient(&Config{Endpoint: "localhost:8500", Watch: WatchConfig{QueryWaitTime: 11 * time.Minute}}); err == nil {
		t.Fatal("accepted excessive watch wait")
	}
}

// A real forward proxy: plain requests use absolute-form URLs; HTTPS uses CONNECT.
func newTestProxy(t *testing.T, secure bool, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method == http.MethodConnect {
			upstream, err := net.DialTimeout("tcp", r.Host, time.Second)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			downstream, buffer, err := w.(http.Hijacker).Hijack()
			if err != nil {
				_ = upstream.Close()
				return
			}
			_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
			_ = buffer.Flush()
			go func() { defer upstream.Close(); defer downstream.Close(); _, _ = io.Copy(upstream, buffer) }()
			go func() { defer upstream.Close(); defer downstream.Close(); _, _ = io.Copy(downstream, upstream) }()
			return
		}
		req := r.Clone(r.Context())
		req.RequestURI = ""
		req.Header.Del("Proxy-Authorization")
		transport := &http.Transport{Proxy: nil}
		defer transport.CloseIdleConnections()
		response, err := transport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer response.Body.Close()
		for k, vs := range response.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	})
	if secure {
		return httptest.NewTLSServer(handler)
	}
	return httptest.NewServer(handler)
}

func TestRealHTTPSTransportAndProxies(t *testing.T) {
	for _, endpointTLS := range []bool{false, true} {
		for _, proxyMode := range []string{"direct", "http", "https"} {
			t.Run(fmt.Sprintf("endpointTLS=%v/proxy=%s", endpointTLS, proxyMode), func(t *testing.T) {
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "k", Value: []byte("secure")}})
				})
				var endpoint *httptest.Server
				if endpointTLS {
					endpoint = httptest.NewTLSServer(handler)
				} else {
					endpoint = httptest.NewServer(handler)
				}
				defer endpoint.Close()
				var calls atomic.Int32
				var proxy *httptest.Server
				if proxyMode != "direct" {
					proxy = newTestProxy(t, proxyMode == "https", &calls)
					defer proxy.Close()
				}
				roots := x509.NewCertPool()
				if endpointTLS {
					roots.AddCert(endpoint.Certificate())
				}
				if proxy != nil && proxyMode == "https" {
					roots.AddCert(proxy.Certificate())
				}
				conf := &Config{Endpoint: endpoint.URL}
				if endpointTLS {
					conf.TLSConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
				}
				if proxy != nil {
					conf.ProxyURL = proxy.URL
				}
				// HTTPS proxy trust for a plain endpoint must use system roots in this API:
				// explicit TLSConfig with HTTP is intentionally rejected.
				if !endpointTLS && proxyMode == "https" {
					t.Skip("HTTP endpoint + custom HTTPS-proxy CA cannot be expressed without conflicting TLSConfig; covered by HTTPS endpoint + HTTPS proxy")
				}
				c := testClient(t, conf)
				if endpointTLS {
					conf.TLSConfig.ServerName = "mutated.invalid"
					conf.Endpoint = "http://invalid.invalid"
				}
				pair, err := c.Get(nil, "k")
				if err != nil || string(pair.Value) != "secure" {
					t.Fatalf("Get = %v, %v", pair, err)
				}
				if proxy != nil && calls.Load() == 0 {
					t.Fatal("explicit proxy was bypassed")
				}
			})
		}
	}
}

func TestRequestTimeoutAndCloseCancellation(t *testing.T) {
	started := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { started <- r.URL.Path; <-r.Context().Done() }))
	t.Cleanup(server.Close)
	t.Run("timeout", func(t *testing.T) {
		c := testClient(t, &Config{Endpoint: server.URL, RequestTimeout: 75 * time.Millisecond})
		done := make(chan error, 1)
		go func() { _, err := c.Get(nil, "timeout"); done <- err }()
		receive(t, started)
		if err := receive(t, done); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout = %v", err)
		}
	})
	t.Run("close", func(t *testing.T) {
		c := testClient(t, &Config{Endpoint: server.URL, RequestTimeout: time.Minute})
		done := make(chan error, 1)
		go func() { _, err := c.Get(nil, "close"); done <- err }()
		receive(t, started)
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if err := receive(t, done); !errors.Is(err, ErrClosed) {
			t.Fatalf("close cause = %v", err)
		}
		if _, err := c.Get(nil, "after-close"); !errors.Is(err, ErrClosed) {
			t.Fatalf("post-close Get = %v", err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("caller-cause", func(t *testing.T) {
		c := testClient(t, &Config{Endpoint: server.URL})
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		done := make(chan error, 1)
		go func() { _, err := c.Get(ctx, "caller-cause"); done <- err }()
		receive(t, started)
		cause := errors.New("caller stopped request")
		cancel(cause)
		if err := receive(t, done); !errors.Is(err, cause) {
			t.Fatalf("caller cause = %v", err)
		}
	})
}

func waitWatch(t *testing.T, h *WatchHandle) error {
	t.Helper()
	select {
	case <-h.Done():
		return h.Wait()
	case <-time.After(testDeadline):
		t.Fatal("watch did not exit")
		return nil
	}
}

func TestWatchIndependentSlowHandlerAndClose(t *testing.T) {
	requests := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		if r.URL.Query().Get("index") != "" {
			<-r.Context().Done()
			return
		}
		replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "shared", Value: []byte("original")}})
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	entered := make(chan struct{})
	release := make(chan struct{}, 1)
	defer close(release)
	slow, err := c.WatchKey(nil, "shared", func(ctx context.Context, s *KeyChange) error { close(entered); <-release; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, entered)
	fastCalled := make(chan string, 1)
	fast, err := c.WatchKey(nil, "shared", func(ctx context.Context, s *KeyChange) error { fastCalled <- string(s.Pair.Value); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if fast == slow {
		t.Fatal("watch handles were shared")
	}
	if got := receive(t, fastCalled); got != "original" {
		t.Fatalf("fast snapshot = %q", got)
	}
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	if err := receive(t, closed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-slow.Done():
		t.Fatal("watch marked done before blocked callback returned")
	default:
	}
	if err := waitWatch(t, fast); !errors.Is(err, ErrClosed) {
		t.Fatalf("fast close cause = %v", err)
	}
	release <- struct{}{}
	if err := waitWatch(t, slow); !errors.Is(err, ErrClosed) {
		t.Fatalf("slow close cause = %v", err)
	}
	// Cleanup releases the callback even if an assertion fails above.
}

func TestWatchTerminalCauses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("index") != "" {
			<-r.Context().Done()
			return
		}
		replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "k", Value: []byte("v")}})
	}))
	t.Cleanup(server.Close)
	for _, kind := range []string{"handler-error", "panic", "context", "stop"} {
		t.Run(kind, func(t *testing.T) {
			c := testClient(t, &Config{Endpoint: server.URL})
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			entered := make(chan struct{}, 1)
			sentinel := errors.New("business sentinel")
			h, err := c.WatchKey(ctx, "k", func(ctx context.Context, s *KeyChange) error {
				entered <- struct{}{}
				if kind == "handler-error" {
					return sentinel
				}
				if kind == "panic" {
					panic("panic sentinel")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			receive(t, entered)
			switch kind {
			case "context":
				cancel(sentinel)
			case "stop":
				h.Stop()
			}
			err = waitWatch(t, h)
			switch kind {
			case "handler-error", "context":
				if !errors.Is(err, sentinel) {
					t.Fatalf("cause = %v", err)
				}
			case "panic":
				var panicErr *WatchPanicError
				if !errors.As(err, &panicErr) || panicErr.Value != "panic sentinel" || len(panicErr.Stack) == 0 {
					t.Fatalf("panic must retain type, value and stack: %v", err)
				}
			case "stop":
				if !errors.Is(err, ErrWatchStopped) {
					t.Fatalf("stop = %v", err)
				}
			}
		})
	}
	c := testClient(t, &Config{Endpoint: server.URL})
	ctx, cancel := context.WithCancelCause(context.Background())
	sentinel := errors.New("already canceled")
	cancel(sentinel)
	if _, err := c.WatchKey(ctx, "k", func(context.Context, *KeyChange) error { return nil }); !errors.Is(err, sentinel) {
		t.Fatalf("already-canceled = %v", err)
	}
	if _, err := c.WatchKey(nil, "k", nil); err == nil {
		t.Fatal("accepted nil watch handler")
	}
}

func TestWatchLongPollTimeoutAndSnapshotIsolation(t *testing.T) {
	requests := make(chan url.Values, 8)
	release := make(chan struct{})
	defer close(release)
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := count.Add(1)
		requests <- r.URL.Query()
		if n == 2 || n == 3 {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if n >= 4 {
			<-r.Context().Done()
			return
		}
		replyJSON(w, uint64(n), consulapi.KVPairs{&consulapi.KVPair{Key: "p/key", Value: []byte("original"), ModifyIndex: uint64(n)}})
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL, RequestTimeout: 40 * time.Millisecond, Watch: WatchConfig{QueryWaitTime: time.Second}})
	snapshots := make(chan *PrefixChange, 4)
	h, err := c.WatchPrefix(nil, "p/", func(ctx context.Context, s *PrefixChange) error { snapshots <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	first := receive(t, snapshots)
	q1 := receive(t, requests)
	q2 := receive(t, requests)
	if !q1.Has("recurse") || q2.Get("index") != "1" || q2.Get("wait") == "" {
		t.Fatalf("long-poll queries = %v, %v", q1, q2)
	}
	// Keep the second request outstanding for several ordinary RequestTimeout periods.
	timer := time.NewTimer(160 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-h.Done():
		t.Fatalf("watch stopped at ordinary timeout: %v", h.Wait())
	case <-timer.C:
	}
	// Retain the read-only snapshot across later publications.
	release <- struct{}{}
	second := receive(t, snapshots)
	if second.Index != 2 || second.Pairs[0].Key != "p/key" || string(second.Pairs[0].Value) != "original" {
		t.Fatalf("snapshot contaminated: %+v", second)
	}
	release <- struct{}{} // Shared latest-state delivery may coalesce; gate v3 until v2 is observed.
	third := receive(t, snapshots)
	if third.Index != 3 {
		t.Fatalf("third index = %d", third.Index)
	}
	if first == second || first.Index != 1 || first.Pairs[0].ModifyIndex != 1 || first.Pairs[0].Key != "p/key" || string(first.Pairs[0].Value) != "original" {
		t.Fatalf("later publication changed retained snapshot: %+v", first)
	}
	q3 := receive(t, requests)
	if q3.Get("index") != "2" {
		t.Fatalf("unexpected long-poll query index: %v", q3)
	}
	h.Stop()
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("stop = %v", err)
	}
}

func TestWatchServiceValidation(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	if h, err := c.WatchService(nil, "", func(context.Context, *ServiceChange) error { return nil }); err == nil || h != nil {
		t.Fatalf("empty service accepted: handle=%v error=%v", h, err)
	}
	if h, err := c.WatchService(nil, "svc", nil); err == nil || h != nil {
		t.Fatalf("nil service handler accepted: handle=%v error=%v", h, err)
	}
	assertNoSharedRequest(t, requests)
}

func TestWatchServiceFixedFiltersAndContextValues(t *testing.T) {
	requests := make(chan url.Values, 4)
	release := make(chan struct{})
	defer close(release)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Query()
		if r.URL.Query().Get("index") != "" {
			<-r.Context().Done()
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		replyJSON(w, 7, []*consulapi.ServiceEntry{{Node: &consulapi.Node{Node: "node", Address: "::1", Datacenter: "dc-watch"}, Service: &consulapi.AgentService{ID: "id", Service: "web", Port: 8080, Tags: []string{"blue", "v2"}}}})
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL, Datacenter: "dc-watch"})
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "preserved")
	snapshots := make(chan *ServiceChange, 1)
	h, err := c.WatchService(ctx, "web", func(ctx context.Context, s *ServiceChange) error {
		if ctx.Value(contextKey{}) != "preserved" {
			t.Error("watch context lost caller values")
		}
		snapshots <- s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	q := receive(t, requests)
	if q.Has("tag") || q.Get("passing") != "1" || q.Get("dc") != "dc-watch" {
		t.Fatalf("watch service query = %v", q)
	}
	release <- struct{}{}
	s := receive(t, snapshots)
	if s.Index != 7 || len(s.Instances) != 1 || s.Instances[0].Endpoint != "[::1]:8080" {
		t.Fatalf("service watch snapshot = %+v", s)
	}
	h.Stop()
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("stop = %v", err)
	}
}

func TestWatchMissingKeyAndOfficialRetry(t *testing.T) {
	var attempts atomic.Int32
	requests := make(chan int32, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		requests <- n
		if n == 1 {
			http.Error(w, "transient failure", http.StatusInternalServerError)
			return
		}
		if n >= 3 {
			<-r.Context().Done()
			return
		}
		w.Header().Set("X-Consul-Index", "2")
		w.Header().Set("X-Consul-LastContact", "0")
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	snapshots := make(chan *KeyChange, 1)
	h, err := c.WatchKey(nil, "missing", func(ctx context.Context, s *KeyChange) error { snapshots <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests)
	// SDK v1.35 uses a five-second first error backoff. Avoid racing that exact boundary.
	select {
	case s := <-snapshots:
		if s.Exists || s.Pair != nil || s.Index != 2 {
			t.Fatalf("missing key snapshot = %+v", s)
		}
	case <-h.Done():
		t.Fatalf("transient HTTP error terminated watch: %v", h.Wait())
	case <-time.After(12 * time.Second):
		t.Fatal("official Plan did not retry transient error")
	}
	if attempts.Load() < 2 {
		t.Fatal("Plan did not retry")
	}
	h.Stop()
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("stop = %v", err)
	}
}

func TestWatchEqualSDKPayloadSuppressedAndRetainedSnapshotUnchanged(t *testing.T) {
	requests := make(chan int32, 8)
	releaseSecond := make(chan struct{})
	defer close(releaseSecond)
	releaseThird := make(chan struct{})
	defer close(releaseThird)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		requests <- n
		switch n {
		case 2:
			select {
			case <-releaseSecond:
			case <-r.Context().Done():
				return
			}
		case 3:
			select {
			case <-releaseThird:
			case <-r.Context().Done():
				return
			}
		}
		if n >= 4 {
			<-r.Context().Done()
			return
		}
		value := "original"
		modify := uint64(1)
		if n == 3 {
			value = "changed"
			modify = 3
		}
		replyJSON(w, uint64(n), consulapi.KVPairs{&consulapi.KVPair{Key: "p/key", Value: []byte(value), ModifyIndex: modify}})
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	snapshots := make(chan *PrefixChange, 8)
	h, err := c.WatchPrefix(nil, "p/", func(ctx context.Context, s *PrefixChange) error { snapshots <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	first := receive(t, snapshots)
	receive(t, requests)
	receive(t, requests)
	// Retain the immutable first snapshot; equal SDK payload must not publish again.
	releaseSecond <- struct{}{}
	if n := receive(t, requests); n != 3 {
		t.Fatalf("request after equal response = %d", n)
	}
	// Plan handlers are synchronous: reaching request 3 proves response 2 has been compared.
	select {
	case s := <-snapshots:
		t.Fatalf("unchanged SDK payload triggered callback: %+v", s)
	default:
	}
	releaseThird <- struct{}{}
	changed := receive(t, snapshots)
	if changed.Index != 3 || changed.Pairs[0].Key != "p/key" || string(changed.Pairs[0].Value) != "changed" {
		t.Fatalf("changed snapshot = %+v", changed)
	}
	if first == changed || first.Index != 1 || first.Pairs[0].ModifyIndex != 1 || first.Pairs[0].Key != "p/key" || string(first.Pairs[0].Value) != "original" {
		t.Fatalf("update modified retained snapshot: %+v", first)
	}
	h.Stop()
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("stop = %v", err)
	}
}

// TestWatchConcurrentCloseAndCreate 验证 Close 不遗漏并发创建的订阅。
func TestWatchConcurrentCloseAndCreate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	for round := 0; round < 10; round++ {
		c := testClient(t, &Config{Endpoint: server.URL})
		start := make(chan struct{})
		type result struct {
			handle *WatchHandle
			err    error
		}
		results := make(chan result, 24)
		var workers sync.WaitGroup
		for i := 0; i < cap(results); i++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				<-start
				h, err := c.WatchKey(nil, "race", func(context.Context, *KeyChange) error { return nil })
				results <- result{h, err}
			}()
		}
		closed := make(chan error, 1)
		go func() { <-start; closed <- c.Close() }()
		close(start)
		if err := receive(t, closed); err != nil {
			t.Fatal(err)
		}
		workers.Wait()
		close(results)
		for r := range results {
			if r.err != nil {
				if !errors.Is(r.err, ErrClosed) {
					t.Fatalf("create after concurrent Close: %v", r.err)
				}
				if r.handle != nil {
					t.Fatal("failed creation returned a handle")
				}
				continue
			}
			if r.handle == nil {
				t.Fatal("successful creation returned nil handle")
			}
			if err := waitWatch(t, r.handle); !errors.Is(err, ErrClosed) {
				t.Fatalf("orphan subscription: %v", err)
			}
		}
	}
}

// TestWatchHandlerClose 验证回调内 Close 不等待自身，不发生死锁。
func TestWatchHandlerClose(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("index") != "" {
			<-r.Context().Done()
			return
		}
		replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "k", Value: []byte("v")}})
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	returned := make(chan struct{})
	late := errors.New("handler error after Close")
	h, err := c.WatchKey(nil, "k", func(ctx context.Context, change *KeyChange) error {
		if err := c.Close(); err != nil {
			return err
		}
		close(returned)
		return late
	})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, returned)
	if err := waitWatch(t, h); !errors.Is(err, ErrClosed) {
		t.Fatalf("Close cause overwritten: %v", err)
	}
}

// TestWatchConcurrentWaitAndStop 验证完成通知安全发布相同最终错误。
func TestWatchConcurrentWaitAndStop(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	c := testClient(t, &Config{Endpoint: server.URL})
	h, err := c.WatchKey(nil, "k", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, started)
	results := make(chan error, 32)
	for i := 0; i < cap(results); i++ {
		go func() { results <- h.Wait() }()
	}
	var stopping sync.WaitGroup
	for i := 0; i < 16; i++ {
		stopping.Add(1)
		go func() { defer stopping.Done(); h.Stop() }()
	}
	stopping.Wait()
	for i := 0; i < cap(results); i++ {
		if err := receive(t, results); !errors.Is(err, ErrWatchStopped) {
			t.Fatalf("Wait = %v", err)
		}
	}
	h.Stop()
	if err := h.Wait(); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("repeated Wait = %v", err)
	}
}

// TestWatchFirstCancellationCause 只断言订阅 context 首次生效原因，不假定跨 goroutine 墙钟顺序。
func TestWatchFirstCancellationCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("index") != "" {
			<-r.Context().Done()
			return
		}
		replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "k", Value: []byte("v")}})
	}))
	t.Cleanup(server.Close)
	for _, first := range []string{"caller", "stop", "close"} {
		t.Run(first, func(t *testing.T) {
			c := testClient(t, &Config{Endpoint: server.URL})
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			entered := make(chan context.Context, 1)
			release := make(chan struct{})
			defer close(release)
			callerErr := errors.New("caller canceled first")
			lateErr := errors.New("late handler failure")
			h, err := c.WatchKey(ctx, "k", func(ctx context.Context, change *KeyChange) error {
				entered <- ctx
				<-release
				return lateErr
			})
			if err != nil {
				t.Fatal(err)
			}
			handlerCtx := receive(t, entered)
			var want error
			switch first {
			case "caller":
				cancel(callerErr)
				want = callerErr
			case "stop":
				h.Stop()
				want = ErrWatchStopped
			case "close":
				_ = c.Close()
				want = ErrClosed
			}
			select {
			case <-handlerCtx.Done():
			case <-time.After(testDeadline):
				t.Fatal("handler context was not canceled")
			}
			if !errors.Is(context.Cause(handlerCtx), want) {
				t.Fatalf("first cause = %v", context.Cause(handlerCtx))
			}
			cancel(lateErr)
			h.Stop()
			_ = c.Close()
			release <- struct{}{}
			if err := waitWatch(t, h); !errors.Is(err, want) {
				t.Fatalf("first cause overwritten: %v, want %v", err, want)
			}
		})
	}
}

// TestWatchDeletionPublishesEmptyState 验证删除不是查询失败，通知完整空状态。
func TestWatchDeletionPublishesEmptyState(t *testing.T) {
	for _, kind := range []string{"key", "prefix", "service"} {
		t.Run(kind, func(t *testing.T) {
			var requests atomic.Int32
			deleteNow := make(chan struct{})
			defer close(deleteNow)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if n > 2 {
					<-r.Context().Done()
					return
				}
				if n == 2 {
					select {
					case <-deleteNow:
					case <-r.Context().Done():
						return
					}
					if kind == "key" {
						w.Header().Set("X-Consul-Index", "2")
						w.Header().Set("X-Consul-LastContact", "0")
						w.WriteHeader(http.StatusNotFound)
					} else {
						replyJSON(w, 2, []any{})
					}
					return
				}
				if kind == "service" {
					replyJSON(w, 1, []*consulapi.ServiceEntry{{Node: &consulapi.Node{Node: "node", Address: "127.0.0.1"}, Service: &consulapi.AgentService{ID: "id", Service: "svc", Port: 80}}})
				} else {
					replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "p/key", Value: []byte("v")}})
				}
			}))
			t.Cleanup(server.Close)
			c := testClient(t, &Config{Endpoint: server.URL})
			counts := make(chan int, 4)
			var h *WatchHandle
			var err error
			switch kind {
			case "key":
				h, err = c.WatchKey(nil, "p/key", func(ctx context.Context, s *KeyChange) error {
					if s == nil {
						return errors.New("nil key change")
					}
					if s.Exists {
						counts <- 1
					} else {
						if s.Pair != nil {
							return errors.New("deleted key retains pair")
						}
						counts <- 0
					}
					return nil
				})
			case "prefix":
				h, err = c.WatchPrefix(nil, "p/", func(ctx context.Context, s *PrefixChange) error {
					if s == nil {
						return errors.New("nil prefix change")
					}
					counts <- len(s.Pairs)
					return nil
				})
			case "service":
				h, err = c.WatchService(nil, "svc", func(ctx context.Context, s *ServiceChange) error {
					if s == nil {
						return errors.New("nil service change")
					}
					counts <- len(s.Instances)
					return nil
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			if n := receive(t, counts); n != 1 {
				t.Fatalf("initial count = %d", n)
			}
			deleteNow <- struct{}{}
			if n := receive(t, counts); n != 0 {
				t.Fatalf("deleted count = %d", n)
			}
			h.Stop()
			if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
				t.Fatal(err)
			}
		})
	}
}

// TestWatchDiagnosticRedaction 检查日志分类，并确保原始错误中的认证信息及响应体不泄漏。
func TestWatchDiagnosticRedaction(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		category string
		status   int
	}{
		{"http", fmt.Errorf("wrapped private-token: %w", consulapi.StatusError{Code: 403, Body: "private-response-body"}), "http_status", 403},
		{"timeout", &url.Error{Op: "Get", URL: "https://user:private-proxy-password@agent/", Err: context.DeadlineExceeded}, "timeout", 0},
		{"network", &url.Error{Op: "Get", URL: "https://user:private-proxy-password@agent/", Err: errors.New("private-network-detail")}, "network", 0},
		{"canceled", context.Canceled, "canceled", 0},
		{"query", errors.New("private-config-content"), "query", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			logWatchQueryError(logger, context.Background(), "key", tt.err)
			if strings.Contains(output.String(), "private-") || strings.Contains(output.String(), "user:") {
				t.Fatalf("sensitive error leaked: %s", output.String())
			}
			var record map[string]any
			if err := json.Unmarshal(output.Bytes(), &record); err != nil {
				t.Fatal(err)
			}
			if record["category"] != tt.category || record["kind"] != "key" || record["status_code"] != float64(tt.status) || record["level"] != "WARN" {
				t.Fatalf("diagnostic = %v", record)
			}
		})
	}
}

// sharedWatchRequest models one blocked HTTP request; tests explicitly release each response.
// No fixture continuously returns an unchanged long-poll result.
type sharedWatchRequest struct {
	query    url.Values
	path     string
	reply    chan sharedWatchReply
	canceled chan struct{}
}
type sharedWatchReply struct {
	index uint64
	body  any
}

func newSharedWatchServer(t *testing.T) (*httptest.Server, <-chan *sharedWatchRequest) {
	t.Helper()
	requests := make(chan *sharedWatchRequest, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := &sharedWatchRequest{query: r.URL.Query(), path: r.URL.Path, reply: make(chan sharedWatchReply, 1), canceled: make(chan struct{})}
		defer close(request.canceled)
		select {
		case requests <- request:
		case <-r.Context().Done():
			return
		}
		select {
		case response := <-request.reply:
			replyJSON(w, response.index, response.body)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	return server, requests
}
func sharedKeyReply(index uint64, value string) sharedWatchReply {
	return sharedWatchReply{index, consulapi.KVPairs{&consulapi.KVPair{Key: "shared", Value: []byte(value), ModifyIndex: index}}}
}
func assertNoSharedRequest(t *testing.T, requests <-chan *sharedWatchRequest) {
	t.Helper()
	select {
	case r := <-requests:
		t.Fatalf("unexpected duplicate query: %s %v", r.path, r.query)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSharedKeyReadOnlyCacheAndRetainedSnapshot(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	a := make(chan *KeyChange, 8)
	first, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error {
		a <- s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests).reply <- sharedKeyReply(1, "original")
	retained := receive(t, a)
	if string(retained.Pair.Value) != "original" {
		t.Fatal(retained)
	}
	pending := receive(t, requests)
	b := make(chan *KeyChange, 8)
	second, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error {
		b <- s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := receive(t, b); got != retained {
		t.Fatal("subscribers did not share the same read-only key snapshot")
	}
	assertNoSharedRequest(t, requests)
	first.Stop()
	if err := waitWatch(t, first); !errors.Is(err, ErrWatchStopped) {
		t.Fatal(err)
	}
	select {
	case <-pending.canceled:
		t.Fatal("stopping one subscriber canceled shared request")
	default:
	}
	pending.reply <- sharedKeyReply(2, "updated")
	if got := receive(t, b); got == retained || string(got.Pair.Value) != "updated" {
		t.Fatal("update must publish a new key snapshot")
	}
	if retained.Index != 1 || retained.Pair.Key != "shared" || retained.Pair.ModifyIndex != 1 || string(retained.Pair.Value) != "original" {
		t.Fatal("update changed retained key snapshot")
	}
	pending = receive(t, requests)
	second.Stop()
	if err := waitWatch(t, second); !errors.Is(err, ErrWatchStopped) {
		t.Fatal(err)
	}
	receive(t, pending.canceled) // Last subscriber must release the blocking HTTP query.
	// A fresh subscriber must establish a new query rather than attach to a stopped Plan.
	third, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	fresh := receive(t, requests)
	if fresh.query.Get("index") != "" && fresh.query.Get("index") != "0" {
		t.Fatalf("new Plan reused stale index: %v", fresh.query)
	}
	third.Stop()
	_ = waitWatch(t, third)
	receive(t, fresh.canceled)
}

func TestSharedSlowWorkerCoalescesLatestAndIndexRollback(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	entered := make(chan uint64, 8)
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	slow, err := c.WatchKey(nil, "shared", func(ctx context.Context, s *KeyChange) error {
		entered <- s.Index
		if calls.Add(1) == 1 {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests).reply <- sharedKeyReply(10, "v10")
	if got := receive(t, entered); got != 10 {
		t.Fatal(got)
	}
	pending := receive(t, requests)
	fastValues := make(chan uint64, 8)
	fast, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error { fastValues <- s.Index; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := receive(t, fastValues); got != 10 {
		t.Fatal(got)
	}
	// Query indexes fall below the subscriber's previously consumed index.
	// Pending delivery must not depend on index > lastIndex.
	for _, index := range []uint64{11, 3, 4} {
		pending.reply <- sharedKeyReply(index, fmt.Sprint(index))
		if got := receive(t, fastValues); got != index {
			t.Fatalf("fast index=%d want=%d", got, index)
		}
		pending = receive(t, requests)
	}
	release <- struct{}{}
	if got := receive(t, entered); got != 4 {
		t.Fatalf("slow received stale intermediate state %d, want latest 4", got)
	}
	select {
	case got := <-entered:
		t.Fatalf("queued intermediate state: %d", got)
	case <-time.After(50 * time.Millisecond):
	}
	slow.Stop()
	fast.Stop()
	_ = waitWatch(t, slow)
	_ = waitWatch(t, fast)
	receive(t, pending.canceled)
}

func TestSharedSubscriberErrorAndPanicIsolation(t *testing.T) {
	for _, kind := range []string{"error", "panic", "context"} {
		t.Run(kind, func(t *testing.T) {
			server, requests := newSharedWatchServer(t)
			c := testClient(t, &Config{Endpoint: server.URL})
			goodValues := make(chan uint64, 4)
			good, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error { goodValues <- s.Index; return nil })
			if err != nil {
				t.Fatal(err)
			}
			receive(t, requests).reply <- sharedKeyReply(1, "first")
			receive(t, goodValues)
			pending := receive(t, requests)
			sentinel := errors.New("subscriber failure")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			entered := make(chan struct{}, 1)
			bad, err := c.WatchKey(ctx, "shared", func(context.Context, *KeyChange) error {
				entered <- struct{}{}
				if kind == "panic" {
					panic("subscriber panic")
				}
				if kind == "error" {
					return sentinel
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			receive(t, entered)
			if kind == "context" {
				cancel(sentinel)
			}
			err = waitWatch(t, bad)
			if kind == "panic" {
				var pe *WatchPanicError
				if !errors.As(err, &pe) || pe.Value != "subscriber panic" {
					t.Fatalf("panic=%v", err)
				}
			} else if !errors.Is(err, sentinel) {
				t.Fatal(err)
			}
			select {
			case <-pending.canceled:
				t.Fatal("failed subscriber stopped shared Plan")
			default:
			}
			pending.reply <- sharedKeyReply(2, "second")
			if got := receive(t, goodValues); got != 2 {
				t.Fatal(got)
			}
			pending = receive(t, requests)
			good.Stop()
			_ = waitWatch(t, good)
			receive(t, pending.canceled)
		})
	}
}

func TestSharedServiceQueryIdentity(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	body := []*consulapi.ServiceEntry{{Node: &consulapi.Node{Node: "node", Address: "::1"}, Service: &consulapi.AgentService{ID: "id", Service: "svc", Port: 80, Tags: []string{"a", "b"}, Meta: map[string]string{"key": "original"}}, Checks: consulapi.HealthChecks{&consulapi.HealthCheck{CheckID: "check", Status: "passing"}}}}
	firstValues := make(chan *ServiceChange, 4)
	a, err := c.WatchService(nil, "svc", func(_ context.Context, s *ServiceChange) error {
		firstValues <- s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request := receive(t, requests)
	if request.path != "/v1/health/service/svc" || request.query.Has("tag") || request.query.Get("passing") != "1" {
		t.Fatalf("service watch must use untagged passing query: %s %v", request.path, request.query)
	}
	request.reply <- sharedWatchReply{1, body}
	retained := receive(t, firstValues)
	pending := receive(t, requests)
	cached := make(chan *ServiceChange, 4)
	b, err := c.WatchService(nil, "svc", func(_ context.Context, s *ServiceChange) error {
		cached <- s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if receive(t, cached) != retained {
		t.Fatal("subscribers did not share the same read-only service snapshot")
	}
	assertNoSharedRequest(t, requests)
	updatedBody := []*consulapi.ServiceEntry{{Node: &consulapi.Node{Node: "node", Address: "::2"}, Service: &consulapi.AgentService{ID: "id", Service: "svc", Port: 81, Tags: []string{"a", "b", "new"}, Meta: map[string]string{"key": "updated"}}, Checks: consulapi.HealthChecks{&consulapi.HealthCheck{CheckID: "check", Status: "warning"}}}}
	pending.reply <- sharedWatchReply{2, updatedBody}
	updated := receive(t, firstValues)
	if receive(t, cached) != updated || updated == retained || updated.Instances[0].Metadata["key"] != "updated" || updated.Instances[0].Checks[0].Status != "warning" {
		t.Fatal("updated service snapshot not shared or not updated")
	}
	instance := retained.Instances[0]
	if retained.Index != 1 || instance.Endpoint != "[::1]:80" || instance.Metadata["key"] != "original" || !reflect.DeepEqual(instance.Tags, []string{"a", "b"}) || instance.Checks[0].Status != "passing" {
		t.Fatal("update modified retained service snapshot")
	}
	pending = receive(t, requests)
	handles := []*WatchHandle{a, b}
	otherRequests := []*sharedWatchRequest{}
	for _, name := range []string{"other", "svc:other"} {
		h, err := c.WatchService(nil, name, func(context.Context, *ServiceChange) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		handles = append(handles, h)
		otherRequests = append(otherRequests, receive(t, requests))
	}
	for i, request := range otherRequests {
		wantPath := []string{"/v1/health/service/other", "/v1/health/service/svc:other"}[i]
		if request.path != wantPath || request.query.Has("tag") || request.query.Get("passing") != "1" {
			t.Fatalf("different service identity/filter mismatch: %s %v", request.path, request.query)
		}
	}
	for _, h := range handles {
		h.Stop()
		_ = waitWatch(t, h)
	}
	receive(t, pending.canceled)
	for _, request := range otherRequests {
		receive(t, request.canceled)
	}
}

func TestSharedLastStopCancelsPlanBeforeSlowHandlerReturns(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	h, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { close(entered); <-release; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests).reply <- sharedKeyReply(1, "value")
	receive(t, entered)
	pending := receive(t, requests)
	h.Stop()
	// Explicit Stop must synchronously unregister, even while the handler is blocked.
	c.watchManager.mu.Lock()
	registered := c.watchManager.queries["key:shared"] != nil
	c.watchManager.mu.Unlock()
	if registered {
		t.Fatal("Stop returned before removing its last subscription")
	}
	receive(t, pending.canceled) // Plan must not wait for the user's blocked handler.
	updates := make(chan *KeyChange, 1)
	replacement, err := c.WatchKey(nil, "shared", func(_ context.Context, change *KeyChange) error { updates <- change; return nil })
	if err != nil {
		t.Fatal(err)
	}
	initial := receive(t, requests)
	if initial.query.Get("index") != "" {
		t.Fatal("replacement reused the canceled Plan")
	}
	initial.reply <- sharedKeyReply(2, "replacement")
	if change := receive(t, updates); string(change.Pair.Value) != "replacement" {
		t.Fatalf("replacement snapshot=%+v", change)
	}
	replacement.Stop()
	_ = waitWatch(t, replacement)
	select {
	case <-h.Done():
		t.Fatal("subscriber completed before handler returned")
	default:
	}
	release <- struct{}{}
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatal(err)
	}
}

// gateLogHandler deliberately holds the old Plan inside its query observer.
// This measures actual local Plan liveness rather than server-side HTTP cleanup latency.
type gateLogHandler struct {
	entered chan struct{}
	release <-chan struct{}
	once    *sync.Once
}

func (h gateLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h gateLogHandler) Handle(context.Context, slog.Record) error {
	h.once.Do(func() { close(h.entered); <-h.release })
	return nil
}
func (h gateLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h gateLogHandler) WithGroup(string) slog.Handler      { return h }

func TestSharedRejoinDoesNotWaitForOldPlanExit(t *testing.T) {
	requests := make(chan int32, 8)
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := count.Add(1)
		requests <- n
		switch n {
		case 1:
			http.Error(w, "test failure", http.StatusInternalServerError)
		case 2:
			reply := sharedKeyReply(2, "replacement")
			replyJSON(w, reply.index, reply.body)
		default:
			<-r.Context().Done()
		}
	}))
	t.Cleanup(server.Close)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	loggerGate := gateLogHandler{entered: make(chan struct{}), release: release, once: &sync.Once{}}
	c := testClient(t, &Config{Endpoint: server.URL, Logger: slog.New(loggerGate)})
	oldCalls := make(chan *KeyChange, 1)
	h, err := c.WatchKey(nil, "shared", func(_ context.Context, change *KeyChange) error { oldCalls <- change; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests)
	receive(t, loggerGate.entered)
	m := c.watchManager
	m.mu.Lock()
	oldQuery := m.queries["key:shared"]
	m.mu.Unlock()
	if oldQuery == nil {
		t.Fatal("old query missing before Stop")
	}
	h.Stop()
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatal(err)
	}
	// The old Plan is still blocked inside its logger, but its map entry is gone.
	m.mu.Lock()
	removed := m.queries["key:shared"] == nil
	m.mu.Unlock()
	if !removed {
		t.Fatal("last subscriber left a stopping query occupying the map")
	}
	type created struct {
		h   *WatchHandle
		err error
	}
	changes := make(chan *KeyChange, 4)
	joined := make(chan created, 1)
	go func() {
		next, err := c.WatchKey(nil, "shared", func(_ context.Context, change *KeyChange) error { changes <- change; return nil })
		joined <- created{next, err}
	}()
	// Both creation and delivery must finish before releasing the old Plan.
	next := receive(t, joined)
	if next.err != nil {
		t.Fatal(next.err)
	}
	if n := receive(t, requests); n != 2 {
		t.Fatalf("replacement initial request=%d", n)
	}
	current := receive(t, changes)
	if current.Index != 2 || string(current.Pair.Value) != "replacement" {
		t.Fatalf("replacement snapshot=%+v", current)
	}
	if n := receive(t, requests); n != 3 {
		t.Fatalf("replacement blocking request=%d", n)
	}
	m.mu.Lock()
	newQuery := m.queries["key:shared"]
	m.mu.Unlock()
	if newQuery == nil || newQuery == oldQuery {
		t.Fatal("replacement did not create a new active query")
	}
	// A late publication from a stopped query must be ignored, not cached or delivered.
	m.publish(oldQuery, &KeyChange{Index: 99, Exists: true, Pair: &consulapi.KVPair{Key: "shared", Value: []byte("stale")}})
	m.mu.Lock()
	oldCached := oldQuery.latest != nil
	m.mu.Unlock()
	if oldCached {
		t.Fatal("stopped query accepted a late snapshot")
	}
	releaseOnce.Do(func() { close(release) })
	// Observe the existing cleanup marker under the manager lock, without requiring
	// a production shared-query done channel or relying on HTTP cleanup timing.
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		m.mu.Lock()
		cleaned := oldQuery.subscribers == nil
		active := m.queries["key:shared"]
		m.mu.Unlock()
		if cleaned {
			if active != newQuery {
				t.Fatal("old Plan cleanup removed the replacement query")
			}
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("old Plan did not finish cleanup after logger release")
		}
	}
	thirdChanges := make(chan *KeyChange, 2)
	third, err := c.WatchKey(nil, "shared", func(_ context.Context, change *KeyChange) error { thirdChanges <- change; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := receive(t, thirdChanges); got != current {
		t.Fatal("third subscriber did not reuse the replacement cache")
	}
	select {
	case n := <-requests:
		t.Fatalf("third subscriber started another Plan: request %d", n)
	case change := <-oldCalls:
		t.Fatalf("stopped subscriber received a late snapshot: %+v", change)
	case change := <-changes:
		t.Fatalf("replacement received unexpected late snapshot: %+v", change)
	case <-time.After(80 * time.Millisecond):
	}
	next.h.Stop()
	third.Stop()
	_ = waitWatch(t, next.h)
	_ = waitWatch(t, third)
}

// IDs belong to independent subscriptions, even when their query is shared.
func TestWatchIDsAcrossKindsAndAfterStop(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	key, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	keyRequest := receive(t, requests)
	sameKey, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	assertNoSharedRequest(t, requests)
	prefix, err := c.WatchPrefix(nil, "shared", func(context.Context, *PrefixChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	prefixRequest := receive(t, requests)
	service, err := c.WatchService(nil, "shared", func(context.Context, *ServiceChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	serviceRequest := receive(t, requests)
	if keyRequest.path != "/v1/kv/shared" || keyRequest.query.Has("recurse") ||
		prefixRequest.path != "/v1/kv/shared" || !prefixRequest.query.Has("recurse") ||
		serviceRequest.path != "/v1/health/service/shared" || serviceRequest.query.Has("tag") || serviceRequest.query.Get("passing") != "1" {
		t.Fatalf("same target across watch types was conflated: key=%s %v prefix=%s %v service=%s %v", keyRequest.path, keyRequest.query, prefixRequest.path, prefixRequest.query, serviceRequest.path, serviceRequest.query)
	}
	handles := []*WatchHandle{key, sameKey, prefix, service}
	seen := make(map[uint64]bool)
	var previous uint64
	for i, h := range handles {
		id := h.ID()
		if id == 0 || seen[id] {
			t.Fatalf("invalid or reused subscription ID: %d", id)
		}
		if i == 0 && id != 1 {
			t.Fatalf("first Client subscription ID=%d, want 1", id)
		}
		if id <= previous {
			t.Fatalf("sequentially allocated ID=%d after %d", id, previous)
		}
		seen[id], previous = true, id
	}
	for _, h := range handles {
		id := h.ID()
		h.Stop()
		if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
			t.Fatal(err)
		}
		if h.ID() != id {
			t.Fatalf("ID changed after completion: %d -> %d", id, h.ID())
		}
	}
	receive(t, keyRequest.canceled)
	receive(t, prefixRequest.canceled)
	receive(t, serviceRequest.canceled)
	fresh, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	freshRequest := receive(t, requests)
	if fresh.ID() <= previous {
		t.Fatalf("new subscription ID=%d reused completed range ending %d", fresh.ID(), previous)
	}
	fresh.Stop()
	_ = waitWatch(t, fresh)
	receive(t, freshRequest.canceled)
}

func TestWatchIDsConcurrentAllocation(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	const count = 96
	type outcome struct {
		h   *WatchHandle
		err error
	}
	results := make(chan outcome, count)
	start := make(chan struct{})
	for i := 0; i < count; i++ {
		go func(kind int) {
			<-start
			var h *WatchHandle
			var err error
			switch kind % 3 {
			case 0:
				h, err = c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
			case 1:
				h, err = c.WatchPrefix(nil, "shared", func(context.Context, *PrefixChange) error { return nil })
			default:
				h, err = c.WatchService(nil, "shared", func(context.Context, *ServiceChange) error { return nil })
			}
			results <- outcome{h, err}
		}(i)
	}
	close(start)
	seen := make(map[uint64]bool, count)
	handles := make([]*WatchHandle, 0, count)
	for i := 0; i < count; i++ {
		result := receive(t, results)
		if result.err != nil {
			t.Fatal(result.err)
		}
		id := result.h.ID()
		if id == 0 || seen[id] {
			t.Fatalf("concurrent allocation reused/invalid ID=%d", id)
		}
		seen[id] = true
		handles = append(handles, result.h)
	}
	active := []*sharedWatchRequest{receive(t, requests), receive(t, requests), receive(t, requests)}
	assertNoSharedRequest(t, requests)
	for _, h := range handles {
		h.Stop()
	}
	for _, h := range handles {
		if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
			t.Fatal(err)
		}
	}
	for _, request := range active {
		receive(t, request.canceled)
	}
}

func TestSharedPrefixReadOnlySnapshotAndNoDuplicate(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	firstValues := make(chan *PrefixChange, 4)
	a, err := c.WatchPrefix(nil, "p/", func(_ context.Context, change *PrefixChange) error {
		firstValues <- change
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first := receive(t, requests)
	first.reply <- sharedWatchReply{1, consulapi.KVPairs{
		&consulapi.KVPair{Key: "p/a", Value: []byte("alpha"), ModifyIndex: 1},
		&consulapi.KVPair{Key: "p/b", Value: []byte("beta"), ModifyIndex: 1},
	}}
	retained := receive(t, firstValues)
	pending := receive(t, requests)
	delivered := make(chan *PrefixChange, 4)
	b, err := c.WatchPrefix(nil, "p/", func(_ context.Context, change *PrefixChange) error {
		delivered <- change
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := receive(t, delivered)
	if got != retained || got.Index != 1 || len(got.Pairs) != 2 || got.Pairs[0].Key != "p/a" || string(got.Pairs[0].Value) != "alpha" || got.Pairs[1] == nil || string(got.Pairs[1].Value) != "beta" {
		t.Fatalf("typed prefix cache contaminated: %+v", got)
	}
	assertNoSharedRequest(t, requests)
	select {
	case duplicate := <-delivered:
		t.Fatalf("duplicate pending consumption: %+v", duplicate)
	case <-time.After(50 * time.Millisecond):
	}
	// Same data with a new HTTP index must still be suppressed by the official Plan.
	pending.reply <- sharedWatchReply{2, consulapi.KVPairs{
		&consulapi.KVPair{Key: "p/a", Value: []byte("alpha"), ModifyIndex: 1},
		&consulapi.KVPair{Key: "p/b", Value: []byte("beta"), ModifyIndex: 1},
	}}
	pending = receive(t, requests)
	select {
	case duplicate := <-delivered:
		t.Fatalf("unchanged data notified again: %+v", duplicate)
	case <-time.After(50 * time.Millisecond):
	}
	pending.reply <- sharedWatchReply{3, consulapi.KVPairs{&consulapi.KVPair{Key: "p/a", Value: []byte("updated"), ModifyIndex: 3}}}
	updated := receive(t, delivered)
	if receive(t, firstValues) != updated || updated == retained || len(updated.Pairs) != 1 || string(updated.Pairs[0].Value) != "updated" {
		t.Fatal("updated prefix snapshot not shared or not updated")
	}
	if retained.Index != 1 || len(retained.Pairs) != 2 || retained.Pairs[0].Key != "p/a" || retained.Pairs[0].ModifyIndex != 1 || string(retained.Pairs[0].Value) != "alpha" || string(retained.Pairs[1].Value) != "beta" {
		t.Fatal("update modified retained prefix snapshot")
	}
	pending = receive(t, requests)
	a.Stop()
	b.Stop()
	_ = waitWatch(t, a)
	_ = waitWatch(t, b)
	receive(t, pending.canceled)
}

func TestWatchIDExhaustion(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	c.watchManager.mu.Lock()
	c.watchManager.nextID = ^uint64(0) - 1
	c.watchManager.mu.Unlock()
	last, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	pending := receive(t, requests)
	if last.ID() != ^uint64(0) {
		t.Fatalf("last valid ID=%d", last.ID())
	}
	for _, sameQuery := range []bool{true, false} {
		var rejected *WatchHandle
		if sameQuery {
			rejected, err = c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil })
		} else {
			rejected, err = c.WatchPrefix(nil, "other/", func(context.Context, *PrefixChange) error { return nil })
		}
		if err == nil || rejected != nil {
			t.Fatalf("exhausted allocation: handle=%v err=%v", rejected, err)
		}
	}
	assertNoSharedRequest(t, requests)
	select {
	case <-pending.canceled:
		t.Fatal("ID exhaustion stopped existing subscription")
	default:
	}
	last.Stop()
	if err := waitWatch(t, last); !errors.Is(err, ErrWatchStopped) {
		t.Fatal(err)
	}
	receive(t, pending.canceled)
	if h, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil }); err == nil || h != nil {
		t.Fatalf("completed IDs reused after exhaustion: handle=%v err=%v", h, err)
	}
	assertNoSharedRequest(t, requests)
}

// KV snapshots reuse SDK objects read-only; service conversion retains independent nested data.
func TestWatchDecodeSDKOwnership(t *testing.T) {
	t.Run("key", func(t *testing.T) {
		source := &consulapi.KVPair{Key: "k", Value: []byte("original"), ModifyIndex: 1}
		snapshot, err := decodeWatchSnapshot[*KeyChange](1, source)
		if err != nil {
			t.Fatal(err)
		}
		got := snapshot.(*KeyChange)
		if got.Pair != source || got.Index != 1 || !got.Exists || &got.Pair.Value[0] != &source.Value[0] {
			t.Fatal("key snapshot must reuse SDK pair and value read-only")
		}
	})
	t.Run("prefix", func(t *testing.T) {
		source := consulapi.KVPairs{&consulapi.KVPair{Key: "p/z", Value: []byte("zulu"), ModifyIndex: 1}, nil, &consulapi.KVPair{Key: "p/a", Value: []byte("alpha")}}
		snapshot, err := decodeWatchSnapshot[*PrefixChange](1, source)
		if err != nil {
			t.Fatal(err)
		}
		got := snapshot.(*PrefixChange)
		if len(got.Pairs) != len(source) || &got.Pairs[0] != &source[0] || got.Pairs[0] != source[0] || got.Pairs[1] != nil || got.Pairs[2] != source[2] {
			t.Fatal("prefix must reuse SDK slice and pairs without sorting or filtering nil")
		}
		if got.Pairs[0].Key != "p/z" || got.Pairs[2].Key != "p/a" || &got.Pairs[0].Value[0] != &source[0].Value[0] {
			t.Fatal("prefix changed SDK order or copied values")
		}
		empty, err := decodeWatchSnapshot[*PrefixChange](2, consulapi.KVPairs(nil))
		if err != nil || empty.(*PrefixChange).Pairs != nil {
			t.Fatalf("nil SDK slice should remain nil: %+v, %v", empty, err)
		}
	})
	t.Run("service", func(t *testing.T) {
		source := []*consulapi.ServiceEntry{{Node: &consulapi.Node{Node: "node", Address: "::1"}, Service: &consulapi.AgentService{ID: "id", Service: "svc", Port: 80, Tags: []string{"a"}, Meta: map[string]string{"key": "original"}}, Checks: consulapi.HealthChecks{&consulapi.HealthCheck{CheckID: "check", Status: "passing", Output: "healthy"}}}}
		snapshot, err := decodeWatchSnapshot[*ServiceChange](1, source)
		if err != nil {
			t.Fatal(err)
		}
		source[0].Node.Address = "::2"
		source[0].Service.ID = "changed"
		source[0].Service.Tags[0] = "changed"
		source[0].Service.Meta["key"] = "changed"
		source[0].Checks[0].Status = "critical"
		source[0].Checks[0].Output = "bad"
		source[0] = nil
		got := snapshot.(*ServiceChange).Instances[0]
		if got.ID != "id" || got.Endpoint != "[::1]:80" || got.Tags[0] != "a" || got.Metadata["key"] != "original" || got.Checks[0].Status != "passing" || got.Checks[0].Output != "healthy" {
			t.Fatal("service cache aliases SDK result")
		}
	})
}

// Result ordering belongs to Consul, not the wrapper. Query tag normalization is tested separately.
func TestResultsPreserveConsulOrder(t *testing.T) {
	t.Run("list-keeps-order-and-nil", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			replyJSON(w, 1, consulapi.KVPairs{&consulapi.KVPair{Key: "p/z"}, nil, &consulapi.KVPair{Key: "p/a"}})
		}))
		t.Cleanup(server.Close)
		c := testClient(t, &Config{Endpoint: server.URL})
		got, err := c.List(nil, "p/")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Pairs) != 3 || got.Pairs[0].Key != "p/z" || got.Pairs[1] != nil || got.Pairs[2].Key != "p/a" {
			t.Fatalf("List sorted or filtered SDK result: %+v", got.Pairs)
		}
	})
	t.Run("prefix-watch-keeps-order-and-nil", func(t *testing.T) {
		server, requests := newSharedWatchServer(t)
		c := testClient(t, &Config{Endpoint: server.URL})
		values := make(chan *PrefixChange, 1)
		h, err := c.WatchPrefix(nil, "p/", func(_ context.Context, change *PrefixChange) error { values <- change; return nil })
		if err != nil {
			t.Fatal(err)
		}
		receive(t, requests).reply <- sharedWatchReply{1, consulapi.KVPairs{&consulapi.KVPair{Key: "p/z"}, nil, &consulapi.KVPair{Key: "p/a"}}}
		got := receive(t, values)
		if len(got.Pairs) != 3 || got.Pairs[0].Key != "p/z" || got.Pairs[1] != nil || got.Pairs[2].Key != "p/a" {
			t.Fatalf("WatchPrefix sorted or filtered SDK result: %+v", got.Pairs)
		}
		pending := receive(t, requests)
		h.Stop()
		_ = waitWatch(t, h)
		receive(t, pending.canceled)
	})
	t.Run("service-watch-keeps-instance-tag-check-order", func(t *testing.T) {
		server, requests := newSharedWatchServer(t)
		c := testClient(t, &Config{Endpoint: server.URL})
		values := make(chan *ServiceChange, 1)
		h, err := c.WatchService(nil, "svc", func(_ context.Context, change *ServiceChange) error { values <- change; return nil })
		if err != nil {
			t.Fatal(err)
		}
		receive(t, requests).reply <- sharedWatchReply{1, []*consulapi.ServiceEntry{
			{Node: &consulapi.Node{Node: "z", Address: "127.0.0.1"}, Service: &consulapi.AgentService{ID: "z", Service: "svc", Port: 80, Tags: []string{"z", "a", "z"}}, Checks: consulapi.HealthChecks{&consulapi.HealthCheck{CheckID: "z"}, &consulapi.HealthCheck{CheckID: "a"}}},
			{Node: &consulapi.Node{Node: "a", Address: "127.0.0.2"}, Service: &consulapi.AgentService{ID: "a", Service: "svc", Port: 81}},
		}}
		got := receive(t, values)
		if len(got.Instances) != 2 || got.Instances[0].ID != "z" || got.Instances[1].ID != "a" {
			t.Fatalf("WatchService sorted instances: %+v", got.Instances)
		}
		first := got.Instances[0]
		if !reflect.DeepEqual(first.Tags, []string{"z", "a", "z"}) || len(first.Checks) != 2 || first.Checks[0].ID != "z" || first.Checks[1].ID != "a" {
			t.Fatalf("WatchService sorted/deduplicated result tags or checks: %+v", first)
		}
		pending := receive(t, requests)
		h.Stop()
		_ = waitWatch(t, h)
		receive(t, pending.canceled)
	})
}

// Target T disambiguates an untyped nil SDK response; typed nils must match the target.
func TestDecodeWatchSnapshotTargetTypes(t *testing.T) {
	tests := []struct {
		name     string
		decode   func(uint64, any) (any, error)
		typedNil any
		wrong    []any
		check    func(*testing.T, any)
	}{
		{"key", decodeWatchSnapshot[*KeyChange], (*consulapi.KVPair)(nil),
			[]any{consulapi.KVPairs(nil), []*consulapi.ServiceEntry(nil), "invalid"},
			func(t *testing.T, value any) {
				got, ok := value.(*KeyChange)
				if !ok || got == nil || got.Index != 42 || got.Exists || got.Pair != nil {
					t.Fatalf("key nil result: %#v", value)
				}
			}},
		{"prefix", decodeWatchSnapshot[*PrefixChange], consulapi.KVPairs(nil),
			[]any{(*consulapi.KVPair)(nil), []*consulapi.ServiceEntry(nil), 1},
			func(t *testing.T, value any) {
				got, ok := value.(*PrefixChange)
				if !ok || got == nil || got.Index != 42 || len(got.Pairs) != 0 {
					t.Fatalf("prefix nil result: %#v", value)
				}
			}},
		{"service", decodeWatchSnapshot[*ServiceChange], []*consulapi.ServiceEntry(nil),
			[]any{(*consulapi.KVPair)(nil), consulapi.KVPairs(nil), true},
			func(t *testing.T, value any) {
				got, ok := value.(*ServiceChange)
				if !ok || got == nil || got.Index != 42 || len(got.Instances) != 0 {
					t.Fatalf("service nil result: %#v", value)
				}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, input := range []any{nil, tt.typedNil} {
				value, err := tt.decode(42, input)
				if err != nil {
					t.Fatal(err)
				}
				tt.check(t, value)
			}
			for _, input := range tt.wrong {
				if value, err := tt.decode(42, input); err == nil {
					t.Fatalf("accepted cross-type SDK data %T: %#v", input, value)
				}
			}
		})
	}
}

// Adapter keeps the exact read-only pointer and original handler error/context.
func checkWatchSnapshotAdapter[T Change](t *testing.T, value T, invalid []any) {
	t.Helper()
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "preserved")
	sentinel := errors.New("handler sentinel")
	calls := 0
	adapter := adaptWatchSnapshotHandler[T](func(gotCtx context.Context, got T) error {
		calls++
		if got != value {
			t.Fatal("adapter copied or replaced read-only snapshot")
		}
		if gotCtx != ctx || gotCtx.Value(contextKey{}) != "preserved" {
			t.Fatal("adapter replaced context")
		}
		return sentinel
	})
	for _, input := range invalid {
		if err := adapter(ctx, input); err == nil {
			t.Fatalf("accepted invalid snapshot %T", input)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid snapshot reached handler %d times", calls)
	}
	if err := adapter(ctx, value); err != sentinel {
		t.Fatalf("handler error not preserved: %v", err)
	}
	if calls != 1 {
		t.Fatalf("handler calls = %d", calls)
	}
	okAdapter := adaptWatchSnapshotHandler[T](func(context.Context, T) error { return nil })
	if err := okAdapter(ctx, value); err != nil {
		t.Fatalf("successful handler error: %v", err)
	}
}

// A handle supplied through a channel avoids the assignment race when callbacks
// start before WatchKey returns. Stop must be safe from its own callback.
func TestWatchHandlerStopsItself(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	handles := make(chan *WatchHandle, 1)
	stopped := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	h, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error {
		self := <-handles
		self.Stop()
		close(stopped)
		<-release
		return errors.New("late callback error")
	})
	if err != nil {
		t.Fatal(err)
	}
	handles <- h
	receive(t, requests).reply <- sharedKeyReply(1, "value")
	receive(t, stopped)
	c.watchManager.mu.Lock()
	registered := c.watchManager.queries["key:shared"] != nil
	c.watchManager.mu.Unlock()
	if registered {
		t.Fatal("handler Stop did not synchronously unregister")
	}
	select {
	case <-h.Done():
		t.Fatal("Done closed inside running callback")
	default:
	}
	release <- struct{}{}
	if err := waitWatch(t, h); !errors.Is(err, ErrWatchStopped) {
		t.Fatalf("Stop cause overwritten: %v", err)
	}
}

func TestWatchConcurrentStopCloseAndParentCancel(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	for round := 0; round < 12; round++ {
		c := testClient(t, &Config{Endpoint: server.URL})
		ctx, cancel := context.WithCancelCause(context.Background())
		callerErr := errors.New("caller stop")
		h, err := c.WatchKey(ctx, "shared", func(context.Context, *KeyChange) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		receive(t, requests) // Ensure the Plan is running before racing all exits.
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); <-start; h.Stop() }()
		go func() { defer wg.Done(); <-start; _ = c.Close() }()
		go func() { defer wg.Done(); <-start; cancel(callerErr) }()
		close(start)
		wg.Wait()
		cause := waitWatch(t, h)
		if !errors.Is(cause, ErrWatchStopped) && !errors.Is(cause, ErrClosed) && !errors.Is(cause, callerErr) {
			t.Fatalf("unexpected concurrent terminal cause: %v", cause)
		}
		h.Stop()
		if h.Wait() != cause {
			t.Fatal("terminal cause changed after completion")
		}
		if next, err := c.WatchKey(nil, "shared", func(context.Context, *KeyChange) error { return nil }); !errors.Is(err, ErrClosed) || next != nil {
			t.Fatalf("closed client accepted subscription: handle=%v error=%v", next, err)
		}
		c.watchManager.mu.Lock()
		remaining := len(c.watchManager.queries)
		c.watchManager.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("Close retained %d queries", remaining)
		}
	}
}

// Stopping the SDK Plan directly simulates an unexpected successful Run exit.
// It is not a public unsubscribe and must propagate to all attached subscribers.
func TestWatchUnexpectedPlanExitEndsSubscribers(t *testing.T) {
	server, requests := newSharedWatchServer(t)
	c := testClient(t, &Config{Endpoint: server.URL})
	changesA, changesB := make(chan *KeyChange, 1), make(chan *KeyChange, 1)
	a, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error { changesA <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests).reply <- sharedKeyReply(1, "value")
	receive(t, changesA)
	pending := receive(t, requests)
	b, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error { changesB <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, changesB)
	c.watchManager.mu.Lock()
	query := c.watchManager.queries["key:shared"]
	c.watchManager.mu.Unlock()
	if query == nil {
		t.Fatal("running query missing")
	}
	query.plan.Stop()
	for _, h := range []*WatchHandle{a, b} {
		if err := waitWatch(t, h); !errors.Is(err, ErrWatchExited) {
			t.Fatalf("unexpected Plan exit = %v", err)
		}
	}
	receive(t, pending.canceled)
	updates := make(chan *KeyChange, 1)
	next, err := c.WatchKey(nil, "shared", func(_ context.Context, s *KeyChange) error { updates <- s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	receive(t, requests).reply <- sharedKeyReply(2, "new")
	if got := receive(t, updates); string(got.Pair.Value) != "new" {
		t.Fatalf("replacement=%+v", got)
	}
	next.Stop()
	_ = waitWatch(t, next)
}

func TestAdaptWatchSnapshotHandler(t *testing.T) {
	t.Run("key", func(t *testing.T) {
		value := &KeyChange{Index: 1, Exists: true, Pair: &consulapi.KVPair{Key: "k", Value: []byte("readonly")}}
		checkWatchSnapshotAdapter(t, value, []any{nil, (*KeyChange)(nil), (*PrefixChange)(nil), (*ServiceChange)(nil), &PrefixChange{}, &ServiceChange{}, consulapi.KVPair{}})
	})
	t.Run("prefix", func(t *testing.T) {
		value := &PrefixChange{Index: 2, Pairs: []*consulapi.KVPair{{Key: "p/k"}}}
		checkWatchSnapshotAdapter(t, value, []any{nil, (*PrefixChange)(nil), (*KeyChange)(nil), (*ServiceChange)(nil), &KeyChange{}, &ServiceChange{}, "invalid"})
	})
	t.Run("service", func(t *testing.T) {
		value := &ServiceChange{Index: 3, Instances: []*ServiceInstance{{ID: "one", Metadata: map[string]string{"zone": "a"}}}}
		checkWatchSnapshotAdapter(t, value, []any{nil, (*ServiceChange)(nil), (*KeyChange)(nil), (*PrefixChange)(nil), &KeyChange{}, &PrefixChange{}, 42})
	})
}
