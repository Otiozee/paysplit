package httpapi

import (
	"net/http"
	"strconv"

	"paysplit/internal/httpx"
	"paysplit/internal/service"
)

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, user)
}

func (a *API) exportPersonalData(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	data, err := a.svc.ExportPersonalData(r.Context(), user)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="paysplit-personal-data.json"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (a *API) updateProfile(w http.ResponseWriter, r *http.Request) {
	var in service.ProfileInput
	if !decode(w, r, &in) {
		return
	}
	userID, _ := httpx.Identity(r)
	user, err := a.svc.UpdateProfile(r.Context(), userID, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, user)
}

func (a *API) setSalaryDay(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SalaryDay *int `json:"salaryDay"`
	}
	if !decode(w, r, &in) {
		return
	}
	userID, _ := httpx.Identity(r)
	user, err := a.svc.SetExpectedSalaryDay(r.Context(), userID, in.SalaryDay)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, user)
}

func (a *API) updateNotificationPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EmailNotifications    bool `json:"emailNotifications"`
		SecurityNotifications bool `json:"securityNotifications"`
	}
	if !decode(w, r, &in) {
		return
	}
	userID, _ := httpx.Identity(r)
	user, err := a.svc.UpdateNotificationPrefs(r.Context(), userID, in.EmailNotifications, in.SecurityNotifications)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, user)
}

func (a *API) dashboard(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	data, err := a.svc.Dashboard(r.Context(), user)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, data)
}

func (a *API) kycStatus(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.KYCStatus(r.Context(), user)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) submitKYC(w http.ResponseWriter, r *http.Request) {
	var in service.SubmitKYCInput
	if !decodeLimit(w, r, &in, 8<<20) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.SubmitKYC(r.Context(), user, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) confirmKYCOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OTP string `json:"otp"`
	}
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.ConfirmKYCOTP(r.Context(), user, in.OTP, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) kycLiveness(w http.ResponseWriter, r *http.Request) {
	provider := a.svc.KYCProvider().Name()
	requirements := map[string]any{
		"provider": provider,
		"method":   "POST",
		"endpoint": "/v1/kyc",
	}
	if provider == "dojah" {
		requirements["mode"] = "provider"
		requirements["requiredFields"] = []string{"idType", "idNumber", "firstName", "lastName", "selfieImage"}
	} else {
		requirements["mode"] = "simulated"
		requirements["requiredFields"] = []string{"idType", "idNumber", "firstName", "lastName"}
	}
	httpx.OK(w, r, requirements)
}
