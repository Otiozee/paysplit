package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/kyc"
	"paysplit/internal/store"
)

type SubmitKYCInput struct {
	IDType      string `json:"idType"`
	IDNumber    string `json:"idNumber"`
	FirstName   string `json:"firstName"`
	LastName    string `json:"lastName"`
	DOB         string `json:"dob"`
	SelfieImage string `json:"selfieImage"`
}

type KYCView struct {
	Status         string `json:"status"`
	LivenessStatus string `json:"livenessStatus"`
	NextStep       string `json:"nextStep"`
	Reason         string `json:"reason,omitempty"`
	IDType         string `json:"idType,omitempty"`
	IDLast4        string `json:"idLast4,omitempty"`
	Provider       string `json:"provider,omitempty"`
	SubmittedAt    *int64 `json:"submittedAt,omitempty"`
	UpdatedAt      int64  `json:"updatedAt,omitempty"`
}

func (s *Service) kycProviderErr(ctx context.Context, err error) error {
	var ke *kyc.Error
	if errors.As(err, &ke) {
		switch {
		case strings.HasPrefix(ke.Code, "invalid_"):
			return httpx.BadRequest(ke.Code, ke.Message)
		case ke.Code == "not_supported":
			return httpx.BadRequest(ke.Code, ke.Message)
		default:
			s.log.ErrorContext(ctx, "kyc provider error", "code", ke.Code, "message", ke.Message)
			return httpx.NewError(502, "kyc_provider_error", "Identity verification is temporarily unavailable. Please try again.")
		}
	}
	return s.internal(ctx, "kyc_provider", err)
}

func (s *Service) SubmitKYC(ctx context.Context, user *model.User, in SubmitKYCInput, ip string) (*KYCView, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	if user.KYCStatus == model.KYCApproved {
		return nil, httpx.Conflict("already_verified", "Your identity is already verified.")
	}
	idType := strings.ToLower(strings.TrimSpace(in.IDType))
	if idType != "bvn" && idType != "nin" {
		return nil, httpx.BadRequest("invalid_id_type", "idType must be bvn or nin.")
	}
	idNumber := strings.TrimSpace(in.IDNumber)
	if len(idNumber) != 11 || !digitsOnly(idNumber) {
		return nil, httpx.BadRequest("invalid_id_number", "Identity number must be 11 digits.")
	}
	first := strings.TrimSpace(in.FirstName)
	last := strings.TrimSpace(in.LastName)
	if first == "" {
		first = user.FirstName
	}
	if last == "" {
		last = user.LastName
	}
	ref := ids.Reference("kyc")
	result, err := s.kyc.Verify(ctx, kyc.VerifyRequest{
		Reference: ref, IDType: idType, IDNumber: idNumber, FirstName: first, LastName: last,
		DOB: in.DOB, Phone: user.Phone, SelfieImage: in.SelfieImage,
	})
	if err != nil {
		return nil, s.kycProviderErr(ctx, err)
	}
	ciphertext, err := s.box.Encrypt(idNumber)
	if err != nil {
		return nil, s.internal(ctx, "encrypt_identity", err)
	}
	now := s.now()
	providerRef := result.ProviderRef
	if providerRef == "" {
		providerRef = ref
	}
	status := result.Status
	if status == "" {
		status = model.KYCPendingReview
	}
	k := &model.KYCVerification{
		ID: ids.New(), UserID: user.ID, Provider: s.kyc.Name(), ProviderRef: providerRef,
		IDType: idType, IDLast4: idNumber[len(idNumber)-4:], IDCiphertext: ciphertext,
		Status: status, LivenessStatus: result.LivenessStatus, Reason: result.Reason,
		NextStep: result.NextStep, CreatedAt: now, UpdatedAt: now,
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateKYC(ctx, tx, k); err != nil {
			return err
		}
		if err := store.SetKYCStatus(ctx, tx, user.ID, status, now); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "kyc.submitted", "kyc_verification", k.ID, ip,
			map[string]string{"provider": k.Provider, "idType": idType, "status": status})
		if status == model.KYCApproved {
			s.notify(ctx, tx, user.ID, "kyc_approved", "Identity verified", "Your identity is verified. You can now create a salary account and activate split rules.")
		} else if status == model.KYCRejected {
			s.notify(ctx, tx, user.ID, "kyc_rejected", "Identity verification failed", result.Reason)
		}
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "submit_kyc", err)
	}
	if status == model.KYCApproved {
		s.mailUser(ctx, user, email.NoticeMessage("Your identity is verified", "You can now open your PaySplit salary account and automate your salary split."), false)
	} else if status == model.KYCRejected {
		s.mailUser(ctx, user, email.NoticeMessage("We could not verify your identity", result.Reason+" Sign in to try again."), false)
	}
	return s.kycViewFrom(user.ID, k), nil
}

func (s *Service) ConfirmKYCOTP(ctx context.Context, user *model.User, otp, ip string) (*KYCView, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	latest, err := store.GetLatestKYC(ctx, s.DB, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.Conflict("kyc_not_started", "Start identity verification first.")
		}
		return nil, s.internal(ctx, "confirm_otp_lookup", err)
	}
	if latest.Status == model.KYCApproved {
		return s.kycViewFrom(user.ID, latest), nil
	}
	otp = strings.TrimSpace(otp)
	if otp == "" {
		return nil, httpx.BadRequest("invalid_otp", "Enter the one-time code.")
	}
	result, err := s.kyc.ConfirmOTP(ctx, latest.ProviderRef, otp)
	if err != nil {
		return nil, s.kycProviderErr(ctx, err)
	}
	now := s.now()
	latest.Status = result.Status
	latest.LivenessStatus = result.LivenessStatus
	latest.Reason = result.Reason
	latest.NextStep = result.NextStep
	latest.UpdatedAt = now
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.UpdateKYC(ctx, tx, latest); err != nil {
			return err
		}
		if err := store.SetKYCStatus(ctx, tx, user.ID, latest.Status, now); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "kyc.otp_confirmed", "kyc_verification", latest.ID, ip,
			map[string]string{"status": latest.Status})
		if latest.Status == model.KYCApproved {
			s.notify(ctx, tx, user.ID, "kyc_approved", "Identity verified", "Your identity is verified. You can now create a salary account and activate split rules.")
		}
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "confirm_kyc_otp", err)
	}
	if latest.Status == model.KYCApproved {
		s.mailUser(ctx, user, email.NoticeMessage("Your identity is verified", "You can now open your PaySplit salary account and automate your salary split."), false)
	}
	return s.kycViewFrom(user.ID, latest), nil
}

func (s *Service) KYCStatus(ctx context.Context, user *model.User) (*KYCView, error) {
	latest, err := store.GetLatestKYC(ctx, s.DB, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &KYCView{Status: user.KYCStatus, NextStep: "submit_identity"}, nil
		}
		return nil, s.internal(ctx, "kyc_status", err)
	}
	view := s.kycViewFrom(user.ID, latest)
	view.Status = user.KYCStatus
	if view.Status == model.KYCApproved {
		view.NextStep = "none"
	}
	return view, nil
}

func (s *Service) kycViewFrom(_ string, k *model.KYCVerification) *KYCView {
	submitted := k.CreatedAt
	return &KYCView{
		Status: k.Status, LivenessStatus: k.LivenessStatus, NextStep: k.NextStep, Reason: k.Reason,
		IDType: k.IDType, IDLast4: k.IDLast4, Provider: k.Provider, SubmittedAt: &submitted, UpdatedAt: k.UpdatedAt,
	}
}

func digitsOnly(s string) bool {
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
