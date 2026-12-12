package service_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExportPersonalDataExcludesSecrets(t *testing.T) {
	svc, _ := newTestService(t)
	u := verifiedUser(t, svc, "export@example.com")
	data, err := svc.ExportPersonalData(t.Context(), u)
	if err != nil {
		t.Fatalf("ExportPersonalData: %v", err)
	}
	var export struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		Wallets       []any `json:"wallets"`
		Transactions  []any `json:"transactions"`
		Notifications []any `json:"notifications"`
	}
	if err := json.Unmarshal(data, &export); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if export.User.ID != u.ID || export.User.Email != u.Email {
		t.Fatalf("export user = %+v, want user %s", export.User, u.ID)
	}
	text := string(data)
	for _, secret := range []string{"passwordHash", "tokenHash", "idCiphertext"} {
		if strings.Contains(text, secret) {
			t.Fatalf("export contains secret field/value %q", secret)
		}
	}
}
