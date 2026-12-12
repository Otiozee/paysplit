// Package kyc abstracts identity verification providers.
package kyc

import (
	"context"
	"encoding/json"
	"fmt"
)

type VerifyRequest struct {
	Reference   string
	IDType      string // bvn | nin
	IDNumber    string
	FirstName   string
	LastName    string
	DOB         string
	Phone       string
	SelfieImage string
}

// Result is a normalised verification outcome. Rejections are results, not
// transport errors; only malformed requests or provider failures are errors.
type Result struct {
	ProviderRef    string
	Status         string
	LivenessStatus string
	Reason         string
	NextStep       string
	Raw            json.RawMessage
}

type Provider interface {
	Name() string
	Verify(ctx context.Context, req VerifyRequest) (*Result, error)
	ConfirmOTP(ctx context.Context, providerRef, otp string) (*Result, error)
	Get(ctx context.Context, providerRef string) (*Result, error)
	VerifyWebhook(header string, body []byte) error
}

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Code
}
