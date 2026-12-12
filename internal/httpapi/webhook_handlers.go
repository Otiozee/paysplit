package httpapi

import (
	"io"
	"net/http"

	"paysplit/internal/httpx"
)

const maxWebhookBytes = 512 << 10

func (a *API) hepaidWebhook(w http.ResponseWriter, r *http.Request) {
	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}
	if err := a.svc.ProcessPaymentWebhook(r.Context(), webhookSignature(r), body); err != nil {
		a.fail(w, r, httpx.Unauthorized("invalid_webhook", "The webhook could not be verified."))
		return
	}
	httpx.OK(w, r, map[string]bool{"received": true})
}

func (a *API) hepaidReturn(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, r, map[string]string{
		"status":    "received",
		"reference": r.URL.Query().Get("reference"),
	})
}

func webhookSignature(r *http.Request) string {
	for _, header := range []string{"X-HePaid-Signature", "X-Webhook-Signature", "HePaid-Signature", "X-Signature"} {
		if v := r.Header.Get(header); v != "" {
			return v
		}
	}
	return ""
}

func (a *API) kycWebhook(w http.ResponseWriter, r *http.Request) {
	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}
	if err := a.svc.ProcessKYCWebhook(r.Context(), webhookSignature(r), body); err != nil {
		a.fail(w, r, httpx.Unauthorized("invalid_webhook", "The webhook could not be verified."))
		return
	}
	httpx.OK(w, r, map[string]bool{"received": true})
}

func readWebhookBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest("invalid_body", "The webhook body could not be read."))
		return nil, false
	}
	return body, true
}
