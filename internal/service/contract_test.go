package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"paysplit/internal/httpx"
	"paysplit/internal/model"
	"paysplit/internal/service"
)

func TestRegisterRejectsPasswordMismatch(t *testing.T) {
	svc, _ := newTestService(t)
	_, err := svc.Register(context.Background(), service.RegisterInput{
		FirstName: "Ada", LastName: "Okafor", Email: "mismatch@example.com",
		Password: "Passw0rd123", ConfirmPassword: "Different123",
		Country: "NG", Phone: "+2348012345678",
	}, "127.0.0.1")
	var apiErr *httpx.APIError
	if err == nil || !errors.As(err, &apiErr) || apiErr.Code != "password_mismatch" {
		t.Fatalf("register mismatch err = %v, want password_mismatch", err)
	}
}

func TestCreateWalletRequiresCategory(t *testing.T) {
	svc, _ := newTestService(t)
	u := verifiedUser(t, svc, "wallet-category@example.com")
	_, err := svc.CreateWallet(context.Background(), u, service.CreateWalletInput{
		Name: "Emergency",
	}, "127.0.0.1")
	var apiErr *httpx.APIError
	if err == nil || !errors.As(err, &apiErr) || apiErr.Code != "invalid_category" {
		t.Fatalf("create wallet err = %v, want invalid_category", err)
	}
}

func TestRulePriorityMustBeWithinOneToTen(t *testing.T) {
	svc, _ := newTestService(t)
	u := verifiedUser(t, svc, "priority@example.com")
	acct := onboard(t, svc, u)
	_ = acct
	wallet, err := svc.CreateWallet(context.Background(), u, service.CreateWalletInput{
		Name: "Savings", Category: "savings",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	_, err = svc.CreateRule(context.Background(), u, service.CreateRuleInput{
		Name: "Savings", DestinationType: model.DestWallet, DestinationID: wallet.ID,
		AllocationMethod: model.MethodFixed, FixedAmount: int64Ptr(100),
		Priority: 11, Status: model.StatusDraft,
	}, "127.0.0.1")
	var apiErr *httpx.APIError
	if err == nil || !errors.As(err, &apiErr) || !strings.Contains(apiErr.Code, "invalid_priority") {
		t.Fatalf("create rule err = %v, want invalid_priority", err)
	}
}
