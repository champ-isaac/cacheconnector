package redis

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

type Client struct {
	raw  *redis.Client
	pipe redis.Pipeliner

	addr         string
	username     string
	password     string
	db           int
	protocol     int
	poolSize     int
	minIdleConns int
	readTimeout  time.Duration
	writeTimeout time.Duration
	enableTLS    bool
	caCertPath   string
	serverName   string
	limits       cache.Limits
}

type Option func(*Client)

func WithAddr(addr string) Option {
	return func(c *Client) {
		c.addr = addr
	}
}
func WithUsername(username string) Option {
	return func(c *Client) {
		c.username = username
	}
}
func WithPassword(password string) Option {
	return func(c *Client) {
		c.password = password
	}
}
func WithDB(db int) Option {
	return func(c *Client) {
		c.db = db
	}
}
func WithProtocol(protocol int) Option {
	return func(c *Client) {
		c.protocol = protocol
	}
}
func WithPoolSize(poolSize int) Option {
	return func(c *Client) {
		c.poolSize = poolSize
	}
}
func WithMinIdleConns(minIdleConns int) Option {
	return func(c *Client) {
		c.minIdleConns = minIdleConns
	}
}
func WithReadTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		c.readTimeout = timeout
	}
}
func WithWriteTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		c.writeTimeout = timeout
	}
}
func WithEnableTLS(enable bool) Option {
	return func(c *Client) {
		c.enableTLS = enable
	}
}
func WithCACertPath(caCertPath string) Option {
	return func(c *Client) {
		c.caCertPath = caCertPath
	}
}
func WithServerName(serverName string) Option {
	return func(c *Client) {
		c.serverName = serverName
	}
}

// WithMaxMemory makes New set the server's memory limit to n bytes with CONFIG
// SET maxmemory once the server answers its Ping. With n <= 0 there is no limit
// and New sends nothing. CONFIG SET is server wide and lasts until the server
// restarts, so the limit applies to every client of that server.
func WithMaxMemory(n int64) Option {
	return func(c *Client) {
		c.limits.MaxMemory = n
	}
}

// WithEvictionPolicy sets the policy that New applies with CONFIG SET
// maxmemory-policy when WithMaxMemory sets a limit. The default is noeviction,
// as in Redis. Without a limit the policy has no effect and New sends nothing.
// CONFIG SET is server wide and lasts until the server restarts, so the policy
// applies to every client of that server.
func WithEvictionPolicy(p cache.EvictionPolicy) Option {
	return func(c *Client) {
		c.limits.Policy = p
	}
}

func New(ctx context.Context, opts ...Option) (*Client, error) {
	client := &Client{
		addr:         "127.0.0.1:6379",
		db:           0,
		protocol:     2,
		poolSize:     10,
		minIdleConns: 3,
		readTimeout:  2 * time.Second,
		writeTimeout: 2 * time.Second,
		enableTLS:    false,
		limits:       cache.Limits{Policy: cache.NoEviction},
	}

	for _, opt := range opts {
		opt(client)
	}

	rsOpts := &redis.Options{
		Addr:         client.addr,
		DB:           client.db,
		Protocol:     client.protocol,
		PoolSize:     client.poolSize,
		MinIdleConns: client.minIdleConns,
		ReadTimeout:  client.readTimeout,
		WriteTimeout: client.writeTimeout,

		ContextTimeoutEnabled: true,
	}
	if client.username != "" {
		rsOpts.Username = client.username
	}
	if client.password != "" {
		rsOpts.Password = client.password
	}
	if client.enableTLS {
		if client.caCertPath == "" || client.serverName == "" {
			return nil, fmt.Errorf("enableTls requires caCertPath %s and servername %s", client.caCertPath, client.serverName)
		}
		tlsCfg, err := buildTLSConfig(client.caCertPath, client.serverName)
		if err != nil {
			return nil, err
		}
		rsOpts.TLSConfig = tlsCfg
	}
	rsClient := redis.NewClient(rsOpts)
	if err := rsClient.Ping(ctx).Err(); err != nil {
		_ = rsClient.Close()
		return nil, err
	}
	if l := client.limits; l.Enabled() {
		err := rsClient.ConfigSet(ctx, "maxmemory-policy", string(l.Policy)).Err()
		if err == nil {
			err = rsClient.ConfigSet(ctx, "maxmemory", strconv.FormatInt(l.MaxMemory, 10)).Err()
		}
		if err != nil {
			_ = rsClient.Close()
			return nil, fmt.Errorf("redis: could not apply the memory limit (max_memory %d, eviction_policy %s): %w", l.MaxMemory, l.Policy, err)
		}
	}
	client.raw = rsClient
	client.pipe = client.raw.Pipeline()
	return client, nil
}

func buildTLSConfig(caCertPath string, serverName string) (*tls.Config, error) {
	caCert, err := os.ReadFile(filepath.Clean(caCertPath)) // #nosec G304 -- trusted config path
	if err != nil {
		return nil, fmt.Errorf("failed to read CA certificate: %w", err)
	}
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM(caCert) {
		return nil, fmt.Errorf("failed to append CA certificate to pool")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    caPool,
		ServerName: serverName,
	}, nil
}

func (c *Client) Raw() *redis.Client {
	return c.raw
}

func (c *Client) Pipe() redis.Pipeliner {
	return c.pipe
}

func (c *Client) Ping(ctx context.Context) string {
	return c.raw.Ping(ctx).Val()
}

func (c *Client) Close() error {
	if c.raw != nil {
		return c.raw.Close()
	}
	return nil
}
