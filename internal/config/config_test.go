package config

import "testing"

func TestLoadConfigRequiresJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when JWT_SECRET is empty")
	}
	t.Setenv("JWT_SECRET", "test-secret")
	cfg, err := LoadConfig()
	if err != nil || cfg.JWTSecret != "test-secret" {
		t.Fatalf("got cfg=%v err=%v", cfg, err)
	}
}
