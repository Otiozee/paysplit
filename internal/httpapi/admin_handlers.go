package httpapi

import (
	"net/http"

	"paysplit/internal/httpx"
	"paysplit/internal/service"
	"paysplit/internal/store"
)

func (a *API) adminMe(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, user)
}

func (a *API) adminOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := a.svc.AdminOverview(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, overview)
}

func (a *API) adminListUsers(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	users, total, err := a.svc.AdminListUsers(r.Context(), r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, users, limit, offset, total)
}

func (a *API) adminGetUser(w http.ResponseWriter, r *http.Request) {
	detail, err := a.svc.AdminUserDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, detail)
}

func (a *API) adminRunSplit(w http.ResponseWriter, r *http.Request) {
	user, err := store.GetUserByID(r.Context(), a.svc.DB, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.RunManualSplit(r.Context(), user, idempotencyKey(r), ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, view)
}

func (a *API) adminSalaryTransactions(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	q := r.URL.Query()
	items, total, err := a.svc.AdminListSalaryTransactions(r.Context(), q.Get("q"), q.Get("status"), q.Get("from"), q.Get("to"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) adminExecutions(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	q := r.URL.Query()
	items, total, err := a.svc.AdminListExecutions(r.Context(), q.Get("q"), q.Get("status"), q.Get("from"), q.Get("to"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) adminAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 50, 200)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	q := r.URL.Query()
	items, total, err := a.svc.AdminListAuditLogs(r.Context(), q.Get("action"), q.Get("actorId"), q.Get("from"), q.Get("to"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) adminCreatePayIn(w http.ResponseWriter, r *http.Request) {
	var in service.SimulatePayInInput
	if !decode(w, r, &in) {
		return
	}
	admin, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.svc.AdminSimulatePayIn(r.Context(), admin, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, result)
}

func (a *API) adminGetPayIn(w http.ResponseWriter, r *http.Request) {
	result, err := a.svc.AdminGetPayIn(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, result)
}
