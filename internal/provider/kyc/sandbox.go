package kyc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"paysplit/internal/model"
	"paysplit/internal/secret"
)

// Sandbox verifies synthetic BVN/NIN values. Any 11-digit number that does not
// end in 000 is accepted. When auto is false the verification stops at an OTP
// step (the sandbox OTP is 123456) so the multi-step client flow can be tested.
type Sandbox struct {
	auto          bool
	webhookSecret string
}

func NewSandbox(auto bool, webhookSecret string) *Sandbox {
	return &Sandbox{auto: auto, webhookSecret: webhookSecret}
}

func (s *Sandbox) Name() string { return "sandbox" }

func refFor(reference string) string {
	sum := sha256.Sum256([]byte(reference))
	return "sbx_kyc_" + hex.EncodeToString(sum[:8])
}

func (s *Sandbox) Verify(_ context.Context, req VerifyRequest) (*Result, error) {
	idType := strings.ToLower(strings.TrimSpace(req.IDType))
	if idType != "bvn" && idType != "nin" {
		return nil, &Error{Code: "invalid_id_type", Message: "idType must be bvn or nin"}
	}
	id := strings.TrimSpace(req.IDNumber)
	if len(id) != 11 || !digits(id) {
		return nil, &Error{Code: "invalid_id_number", Message: "identity number must be 11 digits"}
	}
	if strings.TrimSpace(req.FirstName) == "" || strings.TrimSpace(req.LastName) == "" {
		return nil, &Error{Code: "invalid_name", Message: "firstName and lastName are required"}
	}
	res := &Result{ProviderRef: refFor(req.Reference)}
	if strings.HasSuffix(id, "000") {
		res.Status = model.KYCRejected
		res.LivenessStatus = "not_started"
		res.Reason = "Identity could not be matched to the supplied name."
		res.NextStep = "retry_identity"
		return res, nil
	}
	if s.auto {
		res.Status = model.KYCApproved
		res.LivenessStatus = "approved"
		res.NextStep = "none"
		return res, nil
	}
	res.Status = model.KYCPendingReview
	res.LivenessStatus = "pending"
	res.NextStep = "submit_otp"
	return res, nil
}

func (s *Sandbox) ConfirmOTP(_ context.Context, providerRef, otp string) (*Result, error) {
	if strings.TrimSpace(otp) != "123456" {
		return &Result{
			ProviderRef:    providerRef,
			Status:         model.KYCActionRequired,
			LivenessStatus: "pending",
			Reason:         "The one-time code is incorrect.",
			NextStep:       "submit_otp",
		}, nil
	}
	return &Result{
		ProviderRef:    providerRef,
		Status:         model.KYCApproved,
		LivenessStatus: "approved",
		NextStep:       "none",
	}, nil
}

func (s *Sandbox) Get(_ context.Context, providerRef string) (*Result, error) {
	return &Result{ProviderRef: providerRef, Status: model.KYCPendingReview, LivenessStatus: "pending", NextStep: "submit_otp"}, nil
}

func (s *Sandbox) VerifyWebhook(header string, body []byte) error {
	if s.webhookSecret == "" {
		return nil
	}
	if err := secret.VerifyHMACBody(s.webhookSecret, body, header); err != nil {
		return &Error{Code: "invalid_signature", Message: err.Error()}
	}
	return nil
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
