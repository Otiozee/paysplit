package kyc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"paysplit/internal/model"
)

func TestDojahVerifyChecksLivenessAndIdentityMatch(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "secret" || r.Header.Get("AppId") != "app" {
			t.Errorf("missing Dojah auth headers")
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		switch r.URL.Path {
		case "/api/v1/ml/liveness":
			if payload["image"] != "c2VsZmll" {
				t.Errorf("liveness image = %v", payload["image"])
			}
			_, _ = w.Write([]byte(`{"entity":{"liveness":{"liveness_check":true}}}`))
		case "/api/v1/kyc/bvn/verify":
			if payload["bvn"] != "22222222222" || payload["selfie_image"] != "c2VsZmll" {
				t.Errorf("identity payload = %+v", payload)
			}
			_, _ = w.Write([]byte(`{"entity":{"first_name":"Zed","last_name":"Test","selfie_verification":{"match":true}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := NewDojah(server.URL, "app", "secret", "")
	provider.client = server.Client()
	result, err := provider.Verify(context.Background(), VerifyRequest{
		Reference: "kyc-reference", IDType: "bvn", IDNumber: "22222222222",
		FirstName: "Zed", LastName: "Test", SelfieImage: base64.StdEncoding.EncodeToString([]byte("selfie")),
	})
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if result.Status != model.KYCApproved || result.LivenessStatus != "approved" || result.NextStep != "none" {
		t.Fatalf("Verify() result = %+v, want approved identity and liveness", result)
	}
	if requests != 2 {
		t.Fatalf("provider requests = %d, want 2", requests)
	}
}

func TestDojahVerifyStopsWhenLivenessFails(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"entity":{"liveness":{"liveness_check":false}}}`))
	}))
	defer server.Close()

	provider := NewDojah(server.URL, "app", "secret", "")
	provider.client = server.Client()
	result, err := provider.Verify(context.Background(), VerifyRequest{
		Reference: "kyc-reference", IDType: "nin", IDNumber: "70123456789",
		SelfieImage: base64.StdEncoding.EncodeToString([]byte("selfie")),
	})
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if result.Status != model.KYCRejected || result.LivenessStatus != "rejected" || result.NextStep != "retry_liveness" {
		t.Fatalf("Verify() result = %+v, want liveness rejection", result)
	}
	if requests != 1 {
		t.Fatalf("provider requests = %d, want identity check skipped", requests)
	}
}

func TestDojahVerifyRejectsInvalidSelfieEncoding(t *testing.T) {
	provider := NewDojah("http://unused", "app", "secret", "")
	_, err := provider.Verify(context.Background(), VerifyRequest{
		IDType: "bvn", IDNumber: "22222222222", SelfieImage: "not-base64",
	})
	kycErr, ok := err.(*Error)
	if !ok || kycErr.Code != "invalid_selfie" {
		t.Fatalf("Verify() error = %v, want invalid_selfie", err)
	}
}
