package waste

// PricingAsOf dates the standard global Anthropic API list rates.
// PricingSource cites the published Anthropic API pricing table.
const (
	PricingAsOf   = "2026-11-29"
	PricingSource = "https://platform.claude.com/docs/en/about-claude/pricing"
)

type price struct{ input, output, write5m, write1h, read float64 }

var modelPrices = map[string]price{
	"claude-opus-5-5":   {4, 20, 5, 8, 0.20},
	"claude-sonnet-5-5": {2, 10, 2.50, 4, 0.10},
	"claude-haiku-5-5":  {0.10, 0.50, 0.125, 0.20, 0.01},
	"claude-fable-5-2":  {8, 40, 10, 16, 0.20},
	"claude-mythos-5-2": {8, 40, 10, 16, 0.20},
	"claude-fable-5-1":  {10, 50, 12.50, 20, 0.25},
	"claude-mythos-5-1": {10, 50, 12.50, 20, 0.25},
	"claude-fable-5":    {10, 50, 12.50, 20, 1},
	"claude-mythos-5":   {10, 50, 12.50, 20, 1},
	"claude-opus-5":     {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-8":   {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-7":   {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-6":   {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-5":   {5, 25, 6.25, 10, 0.50},
	"claude-opus-4-1":   {15, 75, 18.75, 30, 1.50},
	"claude-opus-4":     {15, 75, 18.75, 30, 1.50},
	"claude-sonnet-5":   {2, 10, 2.50, 4, 0.20},
	"claude-sonnet-4-6": {3, 15, 3.75, 6, 0.30},
	"claude-sonnet-4-5": {3, 15, 3.75, 6, 0.30},
	"claude-sonnet-4":   {3, 15, 3.75, 6, 0.30},
	"claude-haiku-4-5":  {1, 5, 1.25, 2, 0.10},
}

// Only explicit snapshot IDs may inherit a price. An unfamiliar suffix may
// name a different offering and must be reported as unpriced.
var modelSnapshots = map[string]string{
	"claude-opus-4-5-20251101":   "claude-opus-4-5",
	"claude-opus-4-1-20250805":   "claude-opus-4-1",
	"claude-opus-4-20250514":     "claude-opus-4",
	"claude-sonnet-4-5-20250929": "claude-sonnet-4-5",
	"claude-sonnet-4-20250514":   "claude-sonnet-4",
	"claude-haiku-4-5-20251001":  "claude-haiku-4-5",
}

func responsePrice(model string, inputContext int64) (price, bool) {
	if canonical, ok := modelSnapshots[model]; ok {
		model = canonical
	}
	if model == "claude-haiku-5-5" && inputContext > 100_000 {
		return price{0.50, 2.50, 0.625, 1, 0.05}, true
	}
	p, ok := modelPrices[model]
	return p, ok
}

func (p price) writeCharge(u usage) float64 {
	hour := u.hourWrites()
	return float64(u.Write-hour)*p.write5m + float64(hour)*p.write1h
}

func (p price) usd(u usage) float64 {
	return (float64(u.Input)*p.input + float64(u.Output)*p.output +
		float64(u.Read)*p.read + p.writeCharge(u)) / 1_000_000
}

type money struct {
	usd        float64
	incomplete bool
}

func (m *money) add(amount *float64) {
	if amount == nil {
		m.incomplete = true
		return
	}
	m.usd += *amount
}

func (m money) value() *float64 {
	if m.incomplete {
		return nil
	}
	return &m.usd
}
