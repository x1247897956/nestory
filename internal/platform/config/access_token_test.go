package config

import "testing"

func TestLoadAccessTokenAndDesktopDefault(t *testing.T) {
	t.Setenv("APP_ACCESS_TOKEN", "  my-secret-token  ")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if c.AccessToken != "my-secret-token" {
		t.Fatalf("AccessToken = %q, want %q", c.AccessToken, "my-secret-token")
	}
	if c.Desktop {
		t.Fatalf("Desktop = true, want false by default")
	}
}
