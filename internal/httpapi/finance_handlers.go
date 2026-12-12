package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/service"
)

func (a *API) getSalaryAccount(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	view, err := a.svc.GetSalaryAccount(r.Context(), userID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) ensureSalaryAccount(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.EnsureSalaryAccount(r.Context(), user, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, view)
}

func (a *API) listSalaryPayments(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	userID, _ := httpx.Identity(r)
	items, total, err := a.svc.ListSalaryPayments(r.Context(), userID, limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) listWallets(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	items, err := a.svc.ListWallets(r.Context(), userID, includeArchived)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, items)
}

func (a *API) createWallet(w http.ResponseWriter, r *http.Request) {
	var in service.CreateWalletInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.CreateWallet(r.Context(), user, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, view)
}

func (a *API) getWallet(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	view, err := a.svc.GetWallet(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) updateWallet(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateWalletInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	view, err := a.svc.UpdateWallet(r.Context(), user, r.PathValue("id"), in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) walletTransactions(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	userID, _ := httpx.Identity(r)
	items, total, err := a.svc.WalletTransactions(r.Context(), userID, r.PathValue("id"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) walletToSalary(w http.ResponseWriter, r *http.Request) {
	var in service.WalletToSalaryInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	key := idempotencyKey(r)
	if key == "" {
		a.fail(w, r, httpx.BadRequest("idempotency_key_required", "An Idempotency-Key header is required."))
		return
	}
	tx, err := a.svc.MoveWalletToSalary(r.Context(), user, r.PathValue("id"), in.Amount, key, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, tx)
}

func (a *API) listBanks(w http.ResponseWriter, r *http.Request) {
	banks, err := a.svc.ListBanks(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, banks)
}

func (a *API) resolveAccount(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	result, err := a.svc.ResolveBankAccount(r.Context(), user, strings.TrimSpace(q.Get("bankCode")), strings.TrimSpace(q.Get("accountNumber")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, result)
}

func (a *API) listBeneficiaries(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	items, err := a.svc.ListBeneficiaries(r.Context(), userID, includeArchived)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, items)
}

func (a *API) createBeneficiary(w http.ResponseWriter, r *http.Request) {
	var in service.CreateBeneficiaryInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	b, err := a.svc.CreateBeneficiary(r.Context(), user, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, b)
}

func (a *API) getBeneficiary(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	b, err := a.svc.GetBeneficiary(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, b)
}

func (a *API) updateBeneficiary(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateBeneficiaryInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	b, err := a.svc.UpdateBeneficiary(r.Context(), user, r.PathValue("id"), in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, b)
}

func (a *API) archiveBeneficiary(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.svc.ArchiveBeneficiary(r.Context(), user, r.PathValue("id"), ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (a *API) listRules(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	items, err := a.svc.ListRules(r.Context(), userID, strings.TrimSpace(r.URL.Query().Get("status")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, items)
}

func (a *API) createRule(w http.ResponseWriter, r *http.Request) {
	var in service.CreateRuleInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rule, err := a.svc.CreateRule(r.Context(), user, in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Created(w, r, rule)
}

func (a *API) getRule(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	rule, err := a.svc.GetRule(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, rule)
}

func (a *API) updateRule(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateRuleInput
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rule, err := a.svc.UpdateRule(r.Context(), user, r.PathValue("id"), in, ip(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, rule)
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.svc.DeleteRule(r.Context(), user, r.PathValue("id"), ip(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (a *API) previewSplit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BaseAmount int64 `json:"baseAmount"`
	}
	if !decode(w, r, &in) {
		return
	}
	user, err := a.currentUser(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.svc.PreviewSplit(r.Context(), user, in.BaseAmount)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, result)
}

func (a *API) runNow(w http.ResponseWriter, r *http.Request) {
	user, err := a.currentUser(r)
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

func (a *API) listExecutions(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	userID, _ := httpx.Identity(r)
	items, total, err := a.svc.ListExecutions(r.Context(), userID, limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) getExecution(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	view, err := a.svc.GetExecution(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) getTransfer(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	transfer, err := a.svc.GetTransfer(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, transfer)
}

func (a *API) listTransactions(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	q := r.URL.Query()
	destinationID := firstQuery(q.Get("destinationId"), q.Get("walletId"), q.Get("beneficiaryId"))
	userID, _ := httpx.Identity(r)
	items, total, err := a.svc.ListTransactions(r.Context(), userID,
		q.Get("type"), q.Get("status"), q.Get("q"), destinationID, q.Get("from"), q.Get("to"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) getTransaction(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	view, err := a.svc.GetTransaction(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.OK(w, r, view)
}

func (a *API) receiptPDF(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	data, name, err := a.svc.ReceiptPDF(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeDownload(w, "application/pdf", name, data)
}

func (a *API) statementCSV(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	q := r.URL.Query()
	data, name, err := a.svc.StatementCSV(r.Context(), userID, q.Get("from"), q.Get("to"), q.Get("type"), q.Get("status"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeDownload(w, "text/csv; charset=utf-8", name, data)
}

func (a *API) statementPDF(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	q := r.URL.Query()
	data, name, err := a.svc.StatementPDF(r.Context(), userID, q.Get("from"), q.Get("to"), q.Get("type"), q.Get("status"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeDownload(w, "application/pdf", name, data)
}

func (a *API) listNotifications(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	userID, _ := httpx.Identity(r)
	items, total, unread, err := a.svc.ListNotifications(r.Context(), userID, limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("X-Unread-Count", strconv.FormatInt(unread, 10))
	httpx.Paginated(w, r, items, limit, offset, total)
}

func (a *API) readNotification(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	if err := a.svc.MarkNotificationRead(r.Context(), userID, r.PathValue("id")); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (a *API) readAllNotifications(w http.ResponseWriter, r *http.Request) {
	userID, _ := httpx.Identity(r)
	if err := a.svc.MarkAllNotificationsRead(r.Context(), userID); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func writeDownload(w http.ResponseWriter, contentType, name string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (a *API) beneficiaryTransfers(w http.ResponseWriter, r *http.Request) {
	limit, offset, apiErr := httpx.Pagination(r, 20, 100)
	if apiErr != nil {
		a.fail(w, r, apiErr)
		return
	}
	userID, _ := httpx.Identity(r)
	items, total, err := a.svc.BeneficiaryTransfers(r.Context(), userID, r.PathValue("id"), limit, offset)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.Paginated(w, r, items, limit, offset, total)
}
