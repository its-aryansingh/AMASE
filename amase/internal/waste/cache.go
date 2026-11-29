package waste

import "time"

// CacheEvent estimates the incremental cost of rewriting previously cached input.
type CacheEvent struct {
	Line            int      `json:"line"`
	Kind            string   `json:"kind"`
	GapSeconds      *float64 `json:"gap_seconds"`
	RewrittenTokens int64    `json:"rewritten_tokens"`
	ExtraUSD        *float64 `json:"extra_usd"`
}

func cacheEvent(previous, current response) *CacheEvent {
	before, after := previous.usage, current.usage
	if before == nil || after == nil || before.Read == 0 ||
		float64(after.Write) < 0.8*float64(before.context()) ||
		float64(after.Read) > 0.2*float64(before.Read) {
		return nil
	}
	rewritten := min(after.Write, before.context()-after.Read)
	event := &CacheEvent{Line: current.line, Kind: "unknown_gap", RewrittenTokens: rewritten}
	if !previous.time.IsZero() && !current.time.IsZero() && !current.time.Before(previous.time) {
		gap := current.time.Sub(previous.time)
		seconds := gap.Seconds()
		event.GapSeconds = &seconds
		event.Kind = "prefix_break"
		if gap > 5*time.Minute {
			event.Kind = "ttl_expiry"
		}
	}
	if price, ok := responsePrice(current.model, after.context()); ok {
		averageWrite := price.writeCharge(*after) / float64(after.Write)
		extra := float64(rewritten) * (averageWrite - price.read) / 1_000_000
		event.ExtraUSD = &extra
	}
	return event
}
