package httpapi

import (
	"net/http"

	"paysplit/internal/httpx"
	"paysplit/internal/service"
)

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	var in service.RegisterInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.svc.Register(r.Context(), in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, map[string]any{"user": user, "verificationRequired": true})
}

func (a *API) verifyEmailGET(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	user, err := a.svc.VerifyEmail(r.Context(), token, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]any{"user": user, "emailVerified": true})
}

func (a *API) verifyEmailPOST(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	user, err := a.svc.VerifyEmail(r.Context(), in.Token, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]any{"user": user, "emailVerified": true})
}

func (a *API) resendVerification(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.svc.ResendVerification(r.Context(), in.Email, ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]bool{"sent": true})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	result, err := a.svc.Login(r.Context(), in.Email, in.Password, ip(r), r.UserAgent())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, result)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	token, _ := httpx.Bearer(r)
	if err := a.svc.Logout(r.Context(), token); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (a *API) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.svc.ForgotPassword(r.Context(), in.Email, ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]bool{"sent": true})
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token       string `json:"token"`
		NewPassword string `json:"newPassword"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.svc.ResetPassword(r.Context(), in.Token, in.NewPassword, ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]bool{"reset": true})
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decode(w, r, &in) {
		return
	}
	userID, _ := httpx.Identity(r)
	if err := a.svc.ChangePassword(r.Context(), userID, in.CurrentPassword, in.NewPassword, ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, map[string]bool{"changed": true})
}
