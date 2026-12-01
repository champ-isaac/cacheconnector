package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// SetJSON stores v as JSON under key, as c.Set does. A value that cannot be
// encoded returns the encoding error and c.Set is not called.
func SetJSON[T any](ctx context.Context, c Cache, key string, v T, ttl time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("cache: encode JSON: %w", err)
	}
	return c.Set(ctx, key, b, ttl)
}

// GetJSON reads key and decodes its JSON into a T. The error from c.Get comes
// back as it is, so a miss is still ErrNotFound. Bytes that are not valid JSON
// for T return the decoding error and the zero T.
func GetJSON[T any](ctx context.Context, c Cache, key string) (T, error) {
	var v T
	b, err := c.Get(ctx, key)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(b, &v); err != nil {
		var zero T
		return zero, fmt.Errorf("cache: decode JSON: %w", err)
	}
	return v, nil
}
