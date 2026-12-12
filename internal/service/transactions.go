package service

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/model"
	"paysplit/internal/money"
	"paysplit/internal/pdf"
	"paysplit/internal/store"
)

type TransactionView struct {
	Transaction *model.Transaction  `json:"transaction"`
	Entries     []model.LedgerEntry `json:"entries,omitempty"`
	Transfer    *model.Transfer     `json:"transfer,omitempty"`
}

func (s *Service) ListTransactions(ctx context.Context, userID, txType, status, search, destinationID, from, to string, limit, offset int) ([]model.Transaction, int64, error) {
	start, end, apiErr := isoDateRange(from, to)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	txType = strings.ToLower(strings.TrimSpace(txType))
	status = strings.ToLower(strings.TrimSpace(status))
	items, total, err := store.ListTransactions(ctx, s.DB, store.TxFilter{
		UserID: userID, Type: txType, Status: status, Search: search,
		DestinationID: strings.TrimSpace(destinationID), From: start, To: end,
		Limit: limit, Offset: offset,
	})
	if err != nil {
		return nil, 0, s.internal(ctx, "list_transactions", err)
	}
	return items, total, nil
}

func (s *Service) GetTransaction(ctx context.Context, userID, id string) (*TransactionView, error) {
	t, err := store.GetTransactionByID(ctx, s.DB, id)
	if err != nil {
		return nil, s.storeErr(ctx, "get_transaction", err)
	}
	if t.UserID != userID {
		return nil, httpx.NotFound("not_found", "Transaction not found.")
	}
	entries, err := store.ListLedgerEntries(ctx, s.DB, t.ID)
	if err != nil {
		return nil, s.internal(ctx, "list_entries", err)
	}
	view := &TransactionView{Transaction: t, Entries: entries}
	if t.ExecutionItemID != "" {
		if tr, err := store.GetTransferByExecutionItem(ctx, s.DB, t.ExecutionItemID); err == nil {
			view.Transfer = tr
		}
	}
	return view, nil
}

func (s *Service) ReceiptPDF(ctx context.Context, userID, txID string) ([]byte, string, error) {
	view, err := s.GetTransaction(ctx, userID, txID)
	if err != nil {
		return nil, "", err
	}
	t := view.Transaction
	lines := []string{
		"Reference: " + t.Reference,
		"Type: " + t.Type,
		"Status: " + t.Status,
		"Amount: " + money.FormatCode(t.Amount, t.Currency),
		"Fee: " + money.FormatCode(t.Fee, t.Currency),
		"Source: " + safe(t.Source),
		"Destination: " + safe(t.Destination),
		"Created: " + formatMillis(t.CreatedAt),
	}
	if t.CompletedAt != nil {
		lines = append(lines, "Completed: "+formatMillis(*t.CompletedAt))
	}
	if t.Description != "" {
		lines = append(lines, "Description: "+t.Description)
	}
	if view.Transfer != nil && view.Transfer.FailureReason != "" {
		lines = append(lines, "Reason: "+view.Transfer.FailureReason)
	}
	return pdf.Render("PaySplit Receipt", lines), "receipt-" + t.Reference + ".pdf", nil
}

func (s *Service) StatementCSV(ctx context.Context, userID, from, to, txType, status string) ([]byte, string, error) {
	items, _, err := s.ListTransactions(ctx, userID, txType, status, "", "", from, to, 5000, 0)
	if err != nil {
		return nil, "", err
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"reference", "date", "type", "status", "amount", "fee", "currency", "source", "destination", "description"})
	for _, t := range items {
		_ = w.Write([]string{
			t.Reference,
			formatMillis(t.CreatedAt),
			t.Type,
			t.Status,
			money.Format(t.Amount, t.Currency),
			money.Format(t.Fee, t.Currency),
			t.Currency,
			t.Source,
			t.Destination,
			t.Description,
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, "", s.internal(ctx, "statement_csv", err)
	}
	name := "statement"
	if from != "" || to != "" {
		name += "-" + firstNonEmpty(from, "start") + "-to-" + firstNonEmpty(to, "end")
	}
	return []byte(b.String()), name + ".csv", nil
}

func (s *Service) StatementPDF(ctx context.Context, userID, from, to, txType, status string) ([]byte, string, error) {
	items, _, err := s.ListTransactions(ctx, userID, txType, status, "", "", from, to, 5000, 0)
	if err != nil {
		return nil, "", err
	}
	totals, err := statementTotals(items)
	if err != nil {
		return nil, "", s.internal(ctx, "statement_pdf_totals", err)
	}
	lines := []string{
		"Period: " + statementPeriod(items, from, to),
		fmt.Sprintf("Transactions: %d", len(items)),
		"Totals by transaction type and currency:",
	}
	for _, total := range totals {
		lines = append(lines, fmt.Sprintf("%s (%s): %s; fees: %s; count: %d",
			total.txType, total.currency, money.FormatCode(total.amount, total.currency),
			money.FormatCode(total.fee, total.currency), total.count))
	}
	lines = append(lines, "")
	for _, t := range items {
		lines = append(lines,
			fmt.Sprintf("%s | %s | %s", formatMillis(t.CreatedAt), t.Type, t.Status),
			"Reference: "+safe(t.Reference),
			fmt.Sprintf("Amount: %s | Fee: %s", money.FormatCode(t.Amount, t.Currency), money.FormatCode(t.Fee, t.Currency)),
			"Source: "+safe(t.Source),
			"Destination: "+safe(t.Destination),
			"",
		)
	}
	if len(items) == 0 {
		lines = append(lines, "No transactions in this period.")
	}
	name := "statement"
	if from != "" || to != "" {
		name += "-" + firstNonEmpty(from, "start") + "-to-" + firstNonEmpty(to, "end")
	}
	return pdf.Render("PaySplit Statement", lines), name + ".pdf", nil
}

type statementTotalKey struct {
	currency string
	txType   string
}

type statementTotal struct {
	currency string
	txType   string
	amount   int64
	fee      int64
	count    int
}

func statementTotals(items []model.Transaction) ([]statementTotal, error) {
	byKey := make(map[statementTotalKey]statementTotal)
	for _, tx := range items {
		key := statementTotalKey{currency: strings.ToUpper(tx.Currency), txType: tx.Type}
		total := byKey[key]
		amount, ok := addStatementAmount(total.amount, tx.Amount)
		if !ok {
			return nil, fmt.Errorf("amount total overflows for %s %s", key.currency, key.txType)
		}
		fee, ok := addStatementAmount(total.fee, tx.Fee)
		if !ok {
			return nil, fmt.Errorf("fee total overflows for %s %s", key.currency, key.txType)
		}
		total.currency = key.currency
		total.txType = key.txType
		total.amount = amount
		total.fee = fee
		total.count++
		byKey[key] = total
	}
	out := make([]statementTotal, 0, len(byKey))
	for _, total := range byKey {
		out = append(out, total)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].currency != out[j].currency {
			return out[i].currency < out[j].currency
		}
		return out[i].txType < out[j].txType
	})
	return out, nil
}

func addStatementAmount(total, amount int64) (int64, bool) {
	if amount > 0 && total > math.MaxInt64-amount {
		return 0, false
	}
	if amount < 0 && total < math.MinInt64-amount {
		return 0, false
	}
	return total + amount, true
}

func statementPeriod(items []model.Transaction, from, to string) string {
	start, end := strings.TrimSpace(from), strings.TrimSpace(to)
	if start == "" && end == "" {
		if len(items) == 0 {
			return "All available dates"
		}
		start, end = transactionDate(items[0].CreatedAt), transactionDate(items[0].CreatedAt)
		for _, tx := range items[1:] {
			date := transactionDate(tx.CreatedAt)
			if date < start {
				start = date
			}
			if date > end {
				end = date
			}
		}
	} else {
		if start == "" {
			start = "Beginning"
		}
		if end == "" {
			end = "Present"
		}
	}
	return start + " to " + end
}

func transactionDate(ms int64) string {
	if ms == 0 {
		return "Unknown"
	}
	return store.Time(ms).Format("2006-01-02")
}

func formatMillis(ms int64) string {
	if ms == 0 {
		return ""
	}
	return store.Time(ms).Format("2006-01-02 15:04:05 UTC")
}

func safe(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
