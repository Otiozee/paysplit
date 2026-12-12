package config

import (
	"os"
	"testing"
)

func TestLoadUsesRenderExternalURLWhenBaseURLUnset(t *testing.T) {
	oldBase, hadBase := os.LookupEnv("BASE_URL")
	t.Cleanup(func() {
		if hadBase {
			_ = os.Setenv("BASE_URL", oldBase)
		} else {
			_ = os.Unsetenv("BASE_URL")
		}
	})
	_ = os.Unsetenv("BASE_URL")
	t.Setenv("RENDER_EXTERNAL_URL", "https://paysplit-api-28vb.onrender.com/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.BaseURL != "https://paysplit-api-28vb.onrender.com" {
		t.Fatalf("BaseURL = %q, want Render external URL without trailing slash", cfg.BaseURL)
	}
}
