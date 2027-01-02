package evalkit

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Price is USD per million tokens. In is the uncached input price.
type Price struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

// PricesAsOf dates KnownPrices.
const PricesAsOf = "2026-12-24"

// KnownPrices are OpenAI's standard-tier prices for the models the evals usually run on, copied from
// https://developers.openai.com/api/docs/pricing on PricesAsOf. They only estimate a run's cost and
// enforce its cap; the vendor's bill is what counts. Any other model needs a -price.
var KnownPrices = map[string]Price{
	"gpt-5.6-luna":  {0.20, 1.20},
	"gpt-6-luna":    {0.10, 0.50},
	"gpt-5.6-terra": {2.00, 12.00},
	"gpt-5.6-sol":   {5.00, 30.00},
	"gpt-6-sol":     {2.00, 10.00},
	"gpt-5.4-mini":  {0.75, 4.50},
	"gpt-5.4-nano":  {0.20, 1.25},
	"gpt-4.1-mini":  {0.40, 1.60},
	"gpt-5.5":       {5.00, 30.00},
	"gpt-5.4":       {2.50, 15.00},
	"gpt-5.1":       {1.25, 10.00},
}

// Cost is what a call's tokens cost, with cached input at the full price (an upper bound).
func (p Price) Cost(inputTokens, outputTokens int64) float64 {
	return float64(inputTokens)/1e6*p.In + float64(outputTokens)/1e6*p.Out
}

// ParsePrices reads "model=IN/OUT" specs (USD per million tokens).
func ParsePrices(specs []string) (map[string]Price, error) {
	out := map[string]Price{}
	for _, spec := range specs {
		m, p, ok := strings.Cut(spec, "=")
		in, op, ok2 := strings.Cut(p, "/")
		a, err1 := strconv.ParseFloat(strings.TrimSpace(in), 64)
		b, err2 := strconv.ParseFloat(strings.TrimSpace(op), 64)
		if !ok || !ok2 || err1 != nil || err2 != nil || !isPrice(a) || !isPrice(b) {
			return nil, fmt.Errorf("-price %q: want model=IN/OUT", spec)
		}
		out[strings.TrimSpace(m)] = Price{In: a, Out: b}
	}
	return out, nil
}

// isPrice rules out NaN and infinity, which ParseFloat reads and no cap can hold.
func isPrice(v float64) bool { return v >= 0 && !math.IsInf(v, 1) }
