package mirror

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "strings"
    "time"

    "github.com/go-redis/redis/v8"
)

// filterOptionsCacheEntry is deliberately independent of the analytics
// snapshot. Candidate directories come from PG and the response receives the
// current snapshot id at the HTTP boundary.
type filterOptionsCacheEntry struct {
    Choices  []filterChoice `json:"choices,omitempty"`
    Items    []string       `json:"items"`
    Complete bool           `json:"complete"`
}

func (c *ResultCache) filterOptionsKey(source, category, field, term string) string {
    value := strings.Join([]string{
        "filter-v1",
        strings.TrimSpace(source),
        strings.ToLower(strings.TrimSpace(category)),
        strings.ToLower(strings.TrimSpace(field)),
        strings.ToLower(strings.TrimSpace(term)),
    }, "\x00")
    h := sha256.Sum256([]byte(value))
    return c.prefix + "filter:" + hex.EncodeToString(h[:])
}

// FilterOptions gets a small candidate list from Redis and single-flights
// concurrent misses. The loader is called only when Redis has no valid value;
// callers decide whether the loader should read PG or use the legacy fallback.
func (c *ResultCache) FilterOptions(ctx context.Context, source, category, field, term string, loader func(context.Context) (filterOptionsResult, error)) (filterOptionsResult, error) {
    empty := filterOptionsResult{Items: []string{}, Complete: true}
    if c == nil || c.client == nil {
        return loader(ctx)
    }
    key := c.filterOptionsKey(source, category, field, term)
    decode := func(ctx context.Context) (filterOptionsResult, bool, error) {
        raw, err := c.client.Get(ctx, key).Bytes()
        if err == nil {
            var entry filterOptionsCacheEntry
            if json.Unmarshal(raw, &entry) == nil {
                c.hits.Add(1)
                return filterOptionsResult{Choices: entry.Choices, Items: entry.Items, Complete: entry.Complete}, true, nil
            }
            return empty, false, nil
        }
        if errors.Is(err, redis.Nil) {
            return empty, false, nil
        }
        c.failures.Add(1)
        return empty, false, err
    }
    if value, ok, err := decode(ctx); ok || err != nil {
        return value, err
    }
    c.misses.Add(1)
    result := c.group.DoChan(key, func() (any, error) {
        job, cancel := context.WithTimeout(context.Background(), 2*time.Second)
        defer cancel()
        if value, ok, _ := decode(job); ok {
            return value, nil
        }
        value, err := loader(job)
        if err != nil {
            return nil, err
        }
        entry := filterOptionsCacheEntry{Choices: value.Choices, Items: value.Items, Complete: value.Complete}
        raw, err := json.Marshal(entry)
        if err != nil {
            return nil, err
        }
        // Candidate directories change more often than historical result
        // caches. A short TTL limits stale names while absorbing keystrokes.
        if err := c.client.Set(job, key, raw, 180*time.Second).Err(); err != nil {
            c.failures.Add(1)
        }
        return value, nil
    })
    select {
    case <-ctx.Done():
        return empty, ctx.Err()
    case value := <-result:
        if value.Err != nil {
            return empty, value.Err
        }
        out, ok := value.Val.(filterOptionsResult)
        if !ok {
            return empty, errors.New("invalid filter options cache result")
        }
        return out, nil
    }
}
