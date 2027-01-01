package config

import "testing"

func TestTZRequiresExplicitDeploymentSettings(t *testing.T) {
	t.Setenv("TELEGRAM_BOT_TOKEN", "123:test")
	t.Setenv("BOT_PLATFORM", "tz-server")
	t.Setenv("TELEGRAM_API_BASE", "")
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("TZ inherited public endpoint")
	}
	t.Setenv("TELEGRAM_API_BASE", "http://127.0.0.1:18081")
	if _, err := Load(); err == nil {
		t.Fatal("TZ inherited default database")
	}
	t.Setenv("DATABASE_URL", "postgres://localhost/tz_ledger")
	if cfg, err := Load(); err != nil || !cfg.TZServer {
		t.Fatalf("TZ config: %v", err)
	}
	t.Setenv("BOT_PLATFORM", "tz-server-typo")
	if _, err := Load(); err == nil {
		t.Fatal("unknown platform")
	}
	t.Setenv("BOT_PLATFORM", "")
	t.Setenv("TELEGRAM_API_BASE", "")
	if cfg, err := Load(); err != nil || cfg.TZServer || cfg.TelegramAPIBase != "https://api.telegram.org" {
		t.Fatalf("default: %v", err)
	}
}

func TestTZIgnoresLegacyWatcherCredentials(t *testing.T) {
	t.Setenv("BOT_PLATFORM", "tz-server")
	t.Setenv("TELEGRAM_API_BASE", "https://tz.example.com")
	t.Setenv("TELEGRAM_BOT_TOKEN", "123:test")
	t.Setenv("DATABASE_URL", "postgres://localhost/tz_ledger")
	t.Setenv("CHAIN_WATCHER_URL", "https://watch.example.com")
	t.Setenv("CHAIN_WATCHER_BOT_ID", "old")
	t.Setenv("BOT_FALLBACK_SHARED_DATABASE_URL", "postgres://localhost/old")
	for _, secret := range []string{"", "old"} {
		t.Setenv("CHAIN_WATCHER_SECRET", secret)
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ChainWatcherEnabled() || cfg.SharedFallbackEnabled() || cfg.ChainWatcherSecret != "" || cfg.ChainWatcherURL != "" || cfg.ChainWatcherBotID != "" || cfg.BotFallbackSharedDatabaseURL != "" {
			t.Fatal("TZ retained watcher configuration")
		}
	}
}
