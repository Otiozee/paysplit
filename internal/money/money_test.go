package money

import "testing"

func TestFormatCode(t *testing.T) {
	tests := []struct {
		name     string
		amount   int64
		currency string
		want     string
	}{
		{name: "naira", amount: 600000, currency: "NGN", want: "NGN 6,000.00"},
		{name: "negative", amount: -125050, currency: "ngn", want: "NGN -1,250.50"},
		{name: "blank currency", amount: 12345, want: "123.45"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatCode(tt.amount, tt.currency); got != tt.want {
				t.Fatalf("FormatCode(%d, %q) = %q, want %q", tt.amount, tt.currency, got, tt.want)
			}
		})
	}
}
