// Package money handles integer minor-unit amounts. No monetary value in this
// codebase is ever represented as a float.
package money

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// MinorExponent returns how many decimal places a currency uses. Supported
// launch currencies all use 2 (kobo, cents), but the map keeps the door open.
func MinorExponent(currency string) int {
	switch strings.ToUpper(currency) {
	case "NGN", "USD", "GHS", "KES", "ZAR", "EUR", "GBP":
		return 2
	default:
		return 2
	}
}

var symbols = map[string]string{
	"NGN": "₦", "USD": "$", "GHS": "₵", "KES": "KSh", "ZAR": "R",
	"EUR": "€", "GBP": "£",
}

// Format renders an integer minor-unit amount for humans, e.g. 125050 NGN ->
// "₦1,250.50". It never performs arithmetic on floats.
func Format(minor int64, currency string) string {
	cur := strings.ToUpper(currency)
	out := formatAmount(minor, cur)
	if s, ok := symbols[cur]; ok {
		out = s + out
	} else if cur != "" {
		out = cur + " " + out
	}
	if minor < 0 {
		out = "-" + out
	}
	return out
}

// FormatCode renders a minor-unit amount with its ISO currency code.
func FormatCode(minor int64, currency string) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	amount := formatAmount(minor, cur)
	if cur == "" {
		return amount
	}
	if minor < 0 {
		return cur + " -" + amount
	}
	return cur + " " + amount
}

func formatAmount(minor int64, currency string) string {
	exp := MinorExponent(currency)
	neg := minor < 0
	abs := minor
	if neg {
		if abs == math.MinInt64 {
			abs = math.MaxInt64
		} else {
			abs = -abs
		}
	}
	div := int64(1)
	for i := 0; i < exp; i++ {
		div *= 10
	}
	whole := abs / div
	frac := abs % div
	wholeStr := groupThousands(whole)
	out := wholeStr
	if exp > 0 {
		fracStr := strconv.FormatInt(frac, 10)
		if len(fracStr) < exp {
			fracStr = strings.Repeat("0", exp-len(fracStr)) + fracStr
		}
		out += "." + fracStr
	}
	return out
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
		if len(s) > pre {
			b.WriteByte(',')
		}
	}
	for i := pre; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

// Parse converts a human decimal string ("1250.50") into integer minor units
// using the currency exponent. Commas and surrounding spaces are tolerated.
func Parse(input, currency string) (int64, error) {
	exp := MinorExponent(currency)
	return parseDecimal(input, exp)
}

func parseDecimal(input string, exp int) (int64, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return 0, errors.New("amount is required")
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "_", "")
	if s == "" {
		return 0, errors.New("invalid amount")
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("invalid amount %q", input)
	}
	wholeStr := parts[0]
	if wholeStr == "" {
		wholeStr = "0"
	}
	if !allDigits(wholeStr) {
		return 0, fmt.Errorf("invalid amount %q", input)
	}
	fracStr := ""
	if len(parts) == 2 {
		fracStr = parts[1]
		if !allDigits(fracStr) {
			return 0, fmt.Errorf("invalid amount %q", input)
		}
		if len(fracStr) > exp {
			// Reject rather than silently round so callers cannot hide a fraction
			// of a kobo.
			return 0, fmt.Errorf("amount %q has more than %d decimal places", input, exp)
		}
		fracStr += strings.Repeat("0", exp-len(fracStr))
	} else {
		fracStr = strings.Repeat("0", exp)
	}
	whole, err := strconv.ParseInt(wholeStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("amount too large: %w", err)
	}
	frac, err := strconv.ParseInt(fracStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", input)
	}
	scale := int64(1)
	for i := 0; i < exp; i++ {
		scale *= 10
	}
	if whole > (math.MaxInt64-frac)/scale {
		return 0, errors.New("amount too large")
	}
	out := whole*scale + frac
	if neg {
		out = -out
	}
	return out, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Percent is a percentage stored as integer basis points (1% == 100 bps).
// It marshals as a JSON number of percent (e.g. 12.5) and accepts either a JSON
// number or a string so clients are not forced to use float semantics.
type Percent struct {
	BPS int64
}

func PercentFromBPS(bps int64) Percent { return Percent{BPS: bps} }

// AsFloat is only for presentation, never for money arithmetic.
func (p Percent) AsFloat() float64 { return float64(p.BPS) / 100.0 }

func (p Percent) String() string {
	whole := p.BPS / 100
	frac := p.BPS % 100
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	return fmt.Sprintf("%d.%02d", whole, frac)
}

// ParsePercent parses "12", "12.5" or "12.50" into basis points.
func ParsePercent(input string) (Percent, error) {
	s := strings.TrimSpace(strings.TrimSuffix(input, "%"))
	p, err := parseDecimal(s, 2)
	if err != nil {
		return Percent{}, err
	}
	if p < 0 || p > 10000 {
		return Percent{}, errors.New("percentage must be between 0 and 100")
	}
	return Percent{BPS: p}, nil
}

// Apply returns floor(amount * bps / 10000), guarding against overflow and never
// returning a value greater than amount for percentages <= 100%.
func Apply(amount int64, bps int64) int64 {
	if amount <= 0 || bps <= 0 {
		return 0
	}
	if bps > 10000 {
		bps = 10000
	}
	// amount can be large; use a big-friendly decomposition that avoids overflow.
	q := amount / 10000
	r := amount % 10000
	return q*bps + (r*bps)/10000
}
