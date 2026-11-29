package waste

import (
	"testing"
	"time"
)

func TestCachePatternAndPriceTiers(t *testing.T) {
	first := response{time: time.Unix(0, 0), usage: &usage{Input: 100, Read: 800, Write: 100}}
	next := response{time: first.time.Add(5 * time.Minute), model: "claude-haiku-4-5", usage: &usage{Read: 160, Write: 1100}}
	next.usage.CachedForHour = 1100
	result := cacheEvent(first, next)
	if result == nil || result.Kind != "prefix_break" || result.RewrittenTokens != 840 {
		t.Fatalf("unexpected cache event: %+v", result)
	}
	closeTo(t, result.ExtraUSD, 840.0*(2.0-.1)/1_000_000)
	next.time = time.Time{}
	next.model = "future-model"
	result = cacheEvent(first, next)
	if result == nil || result.Kind != "unknown_gap" || result.ExtraUSD != nil || result.GapSeconds != nil {
		t.Fatalf("unexpected missing-value event: %+v", result)
	}
	next.usage.Read = 161
	if cacheEvent(first, next) != nil {
		t.Fatal("small cache-read decline should not qualify")
	}
	if p, ok := responsePrice("claude-haiku-5-5", 100_000); !ok || p.input != .1 {
		t.Fatalf("unexpected standard Haiku rate: %+v", p)
	}
	if p, ok := responsePrice("claude-haiku-5-5", 100_001); !ok || p.input != .5 {
		t.Fatalf("unexpected long-context Haiku rate: %+v", p)
	}
	if _, ok := responsePrice("claude-haiku-4-5-unverified", 0); ok {
		t.Fatal("unknown variants must not inherit rates")
	}
}
