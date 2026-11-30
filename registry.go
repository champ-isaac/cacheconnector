package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	EnvBackend = "CACHE_BACKEND"

	EnvURL = "CACHE_URL"

	defaultBackend = "inmemory"
)

type Factory func(ctx context.Context, u *url.URL) (Cache, error)

var (
	registryMu sync.RWMutex
	factories  = map[string]Factory{}
)

type Option func(*registration)

type registration struct {
	tlsScheme string
	hasTLS    bool
}

func WithTLS(scheme string) Option {
	return func(r *registration) { r.tlsScheme, r.hasTLS = strings.ToLower(scheme), true }
}

func Register(scheme string, f Factory, opts ...Option) {
	scheme = strings.ToLower(scheme)
	if scheme == "" || f == nil {
		panic("cache: Register needs a scheme and a factory")
	}
	var r registration
	for _, o := range opts {
		o(&r)
	}
	if r.hasTLS && (r.tlsScheme == "" || r.tlsScheme == scheme) {
		panic("cache: WithTLS needs a scheme different from " + scheme)
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := factories[scheme]; dup {
		panic("cache: Register called twice for scheme " + scheme)
	}
	factories[scheme] = f
	if r.hasTLS {
		tlsVariant[scheme] = r.tlsScheme
	}
}

func Backends() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(factories))
	for name := range factories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func Open(ctx context.Context, dsn string) (Cache, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("cache: invalid DSN: %w", redactURLError(err))
	}
	return openURL(ctx, u)
}

type Config struct {
	Driver         string `yaml:"driver"`
	URL            string `yaml:"url"`
	MaxMemory      string `yaml:"max_memory"`
	EvictionPolicy string `yaml:"eviction_policy"`
}

func (c Config) DriverName() string {
	name := strings.ToLower(strings.TrimSpace(c.Driver))
	if dsn := strings.TrimSpace(c.URL); dsn != "" {
		u, err := url.Parse(dsn)
		if err != nil || u.Opaque != "" {
			return ""
		}
		name = strings.ToLower(u.Scheme)
	} else if name == "" {
		name = defaultBackend
	}
	if !plainName(name) {
		return ""
	}
	return name
}

func FromConfig(ctx context.Context, c Config) (Cache, error) {
	if dsn, name := strings.TrimSpace(c.URL), strings.ToLower(strings.TrimSpace(c.Driver)); dsn != "" && name != "" {
		if u, err := url.Parse(dsn); err == nil {
			registryMu.RLock()
			tlsScheme := tlsVariant[name]
			registryMu.RUnlock()
			if scheme := strings.ToLower(u.Scheme); scheme != name && scheme != tlsScheme {
				return nil, fmt.Errorf("cache: driver %s does not match the url scheme %s", safeName(name), safeScheme(u))
			}
		}
	}
	return openConfig(ctx, c)
}

var tlsVariant = map[string]string{}

func openConfig(ctx context.Context, c Config) (Cache, error) {
	if _, err := c.Limits(); err != nil {
		return nil, err
	}
	if dsn := strings.TrimSpace(c.URL); dsn != "" {
		u, err := url.Parse(dsn)
		if err != nil {
			return nil, fmt.Errorf("cache: invalid DSN: %w", redactURLError(err))
		}
		if u, err = c.withLimits(u); err != nil {
			return nil, err
		}
		return openURL(ctx, u)
	}
	name := strings.ToLower(strings.TrimSpace(c.Driver))
	if name == "" {
		name = defaultBackend
	}
	u, err := c.withLimits(&url.URL{Scheme: name})
	if err != nil {
		return nil, err
	}
	return openURL(ctx, u)
}

func FromFile(ctx context.Context, path string) (Cache, error) {
	c, err := ReadConfig(path)
	if err != nil {
		return nil, err
	}
	return FromConfig(ctx, c)
}

func ReadConfig(path string) (Config, error) {
	b, err := os.ReadFile(filepath.Clean(path)) // #nosec G304 -- trusted config path
	if err != nil {
		return Config{}, fmt.Errorf("cache: read config: %w", err)
	}
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	for i := countLeadingEmptyDocs(b); i > 0; i-- {
		var skip yaml.Node
		_ = dec.Decode(&skip)
	}
	switch err := dec.Decode(&c); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return Config{}, yamlError(path, err)
	default:

		for {
			var extra yaml.Node
			err := dec.Decode(&extra)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return Config{}, yamlError(path, err)
			}
			if !emptyDocument(&extra) {
				return Config{}, fmt.Errorf("cache: config %s has more than one YAML document", path)
			}
		}
	}
	if strings.TrimSpace(c.Driver) == "" && strings.TrimSpace(c.URL) == "" {
		return Config{}, fmt.Errorf("cache: config %s sets neither driver nor url", path)
	}
	if _, err := c.Limits(); err != nil {
		return Config{}, fmt.Errorf("cache: config %s: %w", path, err)
	}
	return c, nil
}

func FromEnv(ctx context.Context) (Cache, error) {
	return openConfig(ctx, Config{
		Driver:         os.Getenv(EnvBackend),
		URL:            os.Getenv(EnvURL),
		MaxMemory:      os.Getenv(EnvMaxMemory),
		EvictionPolicy: os.Getenv(EnvEvictionPolicy),
	})
}

func openURL(ctx context.Context, u *url.URL) (Cache, error) {
	scheme := strings.ToLower(u.Scheme)
	registryMu.RLock()
	f, ok := factories[scheme]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("cache: unknown backend %s (registered: %s); did you import its package?",
			safeScheme(u), strings.Join(Backends(), ", "))
	}
	return f(ctx, u)
}

func countLeadingEmptyDocs(b []byte) int {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	n := 0
	for {
		var d yaml.Node
		if dec.Decode(&d) != nil || !emptyDocument(&d) {
			return n
		}
		n++
	}
}

func yamlError(path string, err error) error {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		return fmt.Errorf("cache: parse config %s: invalid YAML content (expected one mapping with only the keys \"driver\", \"url\", \"max_memory\" and \"eviction_policy\", each set once, and text values)", path)
	}
	return fmt.Errorf("cache: parse config %s: YAML syntax error", path)
}

func emptyDocument(n *yaml.Node) bool {
	if n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return false
	}
	v := n.Content[0]
	return v.Kind == yaml.ScalarNode && v.Tag == "!!null" && v.Value == ""
}

func safeName(name string) string {
	if !plainName(name) {
		return notAName
	}
	return strconv.Quote(name)
}

const notAName = "(not a valid name)"

func safeScheme(u *url.URL) string {
	if u.Opaque != "" {
		return notAName
	}
	return safeName(strings.ToLower(u.Scheme))
}

func plainName(name string) bool {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}

func redactURLError(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}
