package kyc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"paysplit/internal/model"
	"paysplit/internal/secret"
)

// Dojah integrates the live identity provider. It is only selected when
// KYC_PROVIDER=dojah and both credentials are configured.
type Dojah struct {
	baseURL       string
	appID         string
	apiKey        string
	webhookSecret string
	client        *http.Client
}

func NewDojah(baseURL, appID, apiKey, webhookSecret string) *Dojah {
	return &Dojah{
		baseURL:       strings.TrimRight(baseURL, "/"),
		appID:         appID,
		apiKey:        apiKey,
		webhookSecret: webhookSecret,
		client:        &http.Client{Timeout: 25 * time.Second},
	}
}

func (d *Dojah) Name() string { return "dojah" }

func dojahRef(reference string) string {
	sum := sha256.Sum256([]byte(reference))
	return "dojah_" + hex.EncodeToString(sum[:8])
}

type dojahResponse struct {
	Entity map[string]any `json:"entity"`
	Error  any            `json:"error"`
	Status any            `json:"status"`
}

func (d *Dojah) post(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+path, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("AppId", d.appID)
	req.Header.Set("Authorization", d.apiKey)
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, &Error{Code: "network_error", Message: err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, &Error{Code: "read_error", Message: err.Error()}
	}
	if resp.StatusCode >= 400 {
		return nil, &Error{Code: "provider_error", Message: fmt.Sprintf("Dojah returned %d", resp.StatusCode)}
	}
	var body dojahResponse
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, &Error{Code: "decode_error", Message: "unexpected Dojah response"}
	}
	if body.Entity == nil {
		return nil, &Error{Code: "decode_error", Message: "Dojah response is missing its entity"}
	}
	return body.Entity, nil
}

func normalizeImage(image string) (string, error) {
	image = strings.TrimSpace(image)
	if i := strings.Index(image, ";base64,"); i >= 0 {
		image = image[i+len(";base64,"):]
	}
	decoded, err := base64.StdEncoding.DecodeString(image)
	if err != nil || len(decoded) == 0 {
		return "", &Error{Code: "invalid_selfie", Message: "selfieImage must contain a base64-encoded image"}
	}
	return image, nil
}

func (d *Dojah) Verify(ctx context.Context, req VerifyRequest) (*Result, error) {
	idType := strings.ToLower(strings.TrimSpace(req.IDType))
	if idType != "bvn" && idType != "nin" {
		return nil, &Error{Code: "invalid_id_type", Message: "idType must be bvn or nin"}
	}
	image, err := normalizeImage(req.SelfieImage)
	if err != nil {
		return nil, err
	}

	livenessEntity, err := d.post(ctx, "/api/v1/ml/liveness", map[string]any{"image": image})
	if err != nil {
		return nil, err
	}
	liveness, _ := livenessEntity["liveness"].(map[string]any)
	passed, ok := liveness["liveness_check"].(bool)
	if !ok {
		return nil, &Error{Code: "decode_error", Message: "Dojah liveness response is incomplete"}
	}
	providerRef := dojahRef(req.Reference)
	if !passed {
		return &Result{
			ProviderRef: providerRef, Status: model.KYCRejected,
			LivenessStatus: "rejected", Reason: "Liveness check was not passed.",
			NextStep: "retry_liveness",
		}, nil
	}

	payload := map[string]any{
		"selfie_image": image, "first_name": req.FirstName, "last_name": req.LastName,
	}
	payload[idType] = req.IDNumber
	entity, err := d.post(ctx, "/api/v1/kyc/"+idType+"/verify", payload)
	if err != nil {
		return nil, err
	}
	if valid, exists := entity["status"].(bool); exists && !valid {
		return &Result{
			ProviderRef: providerRef, Status: model.KYCRejected,
			LivenessStatus: "approved", Reason: firstString(entity, "message", "reason"),
			NextStep: "retry_identity",
		}, nil
	}
	selfie, _ := entity["selfie_verification"].(map[string]any)
	matched, ok := selfie["match"].(bool)
	if !ok {
		return nil, &Error{Code: "decode_error", Message: "Dojah identity response is missing selfie verification"}
	}
	if !matched {
		return &Result{
			ProviderRef: providerRef, Status: model.KYCRejected,
			LivenessStatus: "approved", Reason: "The selfie did not match the identity record.",
			NextStep: "retry_identity",
		}, nil
	}
	first := firstString(entity, "firstname", "first_name", "firstName")
	last := firstString(entity, "lastname", "last_name", "lastName", "surname")
	if first != "" && req.FirstName != "" && !strings.EqualFold(first, req.FirstName) {
		return &Result{
			ProviderRef: providerRef, Status: model.KYCActionRequired,
			LivenessStatus: "approved", Reason: "Identity details do not match the supplied name.",
			NextStep: "retry_identity",
		}, nil
	}
	if last != "" && req.LastName != "" && !strings.EqualFold(last, req.LastName) {
		return &Result{
			ProviderRef: providerRef, Status: model.KYCActionRequired,
			LivenessStatus: "approved", Reason: "Identity details do not match the supplied name.",
			NextStep: "retry_identity",
		}, nil
	}
	return &Result{
		ProviderRef: providerRef, Status: model.KYCApproved,
		LivenessStatus: "approved", NextStep: "none",
	}, nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func (d *Dojah) ConfirmOTP(_ context.Context, _ string, _ string) (*Result, error) {
	return nil, &Error{Code: "not_supported", Message: "Dojah verification does not use OTP in this integration"}
}

func (d *Dojah) Get(_ context.Context, providerRef string) (*Result, error) {
	return &Result{ProviderRef: providerRef, Status: model.KYCPendingReview, NextStep: "wait"}, nil
}

func (d *Dojah) VerifyWebhook(header string, body []byte) error {
	if d.webhookSecret == "" {
		return &Error{Code: "webhook_not_configured", Message: "KYC_WEBHOOK_SECRET is not set"}
	}
	if err := secret.VerifyHMACBody(d.webhookSecret, body, header); err != nil {
		return &Error{Code: "invalid_signature", Message: err.Error()}
	}
	return nil
}

var _ Provider = (*Sandbox)(nil)
var _ Provider = (*Dojah)(nil)
