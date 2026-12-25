package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/maxjkfc/maxos/pkg/config"
)

func TestLoadReadsTheTimezoneFromTheEnvironment(t *testing.T) {
	tests := []struct {
		name string
		zone string
		want string
	}{
		{"a zone of the IANA database", "America/New_York", "America/New_York"},
		{"a zone with spaces around it", "  Europe/Paris ", "Europe/Paris"},
		{"UTC", "UTC", "UTC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MAXOS_DATABASE_URL", "postgres://example")
			t.Setenv("MAXOS_TIMEZONE", tt.zone)

			cfg, err := config.Load(false)

			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Timezone == nil || cfg.Timezone.String() != tt.want {
				t.Fatalf("Timezone = %v, want %s", cfg.Timezone, tt.want)
			}
		})
	}
}

func TestLoadTakesTheDefaultTimezoneWhenNoneIsSet(t *testing.T) {
	for _, tt := range []struct{ name, zone string }{{"empty", ""}, {"only spaces", "   "}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MAXOS_DATABASE_URL", "postgres://example")
			t.Setenv("MAXOS_TIMEZONE", tt.zone)

			cfg, err := config.Load(false)

			if err != nil {
				t.Fatalf("Load: %v, want the default zone to load: the variable is optional", err)
			}
			want, err := time.LoadLocation(config.DefaultTimezone)
			if err != nil {
				t.Fatalf("DefaultTimezone %q is not a zone of the IANA database: %v", config.DefaultTimezone, err)
			}
			if cfg.Timezone == nil || cfg.Timezone.String() != want.String() {
				t.Fatalf("Timezone = %v, want the default, %s", cfg.Timezone, want)
			}
			// The user lives in Taiwan, which is eight hours ahead of UTC all the year
			// round: the default is what puts the user's day on the calendar.
			if _, offset := time.Date(2026, time.July, 1, 0, 0, 0, 0, cfg.Timezone).Zone(); offset != 8*60*60 {
				t.Errorf("the default zone is %d seconds from UTC, want 8 hours", offset)
			}
		})
	}
}

func TestLoadRefusesATimezoneThatIsNotOne(t *testing.T) {
	for _, zone := range []string{"Mars/Olympus_Mons", "UTC+8", "not a zone"} {
		t.Run(zone, func(t *testing.T) {
			t.Setenv("MAXOS_DATABASE_URL", "postgres://example")
			t.Setenv("MAXOS_TIMEZONE", zone)

			_, err := config.Load(false)

			if err == nil {
				t.Fatalf("Load took %q for a timezone", zone)
			}
			if !strings.Contains(err.Error(), "MAXOS_TIMEZONE") || !strings.Contains(err.Error(), zone) {
				t.Errorf("err = %q, want it to name the variable and the value it refused", err)
			}
		})
	}
}

func TestLoadAdvisorIsThereOnlyWithAKey(t *testing.T) {
	t.Setenv("MAXOS_ANTHROPIC_API_KEY", "  ")
	t.Setenv("MAXOS_ANTHROPIC_MODEL", "claude-opus-5-6")
	if got, ok := config.LoadAdvisor(); ok {
		t.Errorf("LoadAdvisor with a key of spaces = %+v, want none", got)
	}

	t.Setenv("MAXOS_ANTHROPIC_API_KEY", " sk-ant-test \n")
	got, ok := config.LoadAdvisor()
	if want := (config.Advisor{Key: "sk-ant-test", Model: "claude-opus-5-6"}); !ok || got != want {
		t.Errorf("LoadAdvisor = %+v, %v, want %+v", got, ok, want)
	}
}

func TestLoadTailnetTakesTheNameAndTheAccount(t *testing.T) {
	// As `tailscale status --json` writes the name, with the final dot.
	t.Setenv("MAXOS_TAILSCALE_HOST", " mac-mini.example-tailnet.ts.net. ")
	t.Setenv("MAXOS_TAILSCALE_LOGIN", " you@example.com ")

	got, err := config.LoadTailnet()

	want := config.Tailnet{Host: "mac-mini.example-tailnet.ts.net", Login: "you@example.com"}
	if err != nil || got != want {
		t.Fatalf("LoadTailnet = %+v, %v, want %+v", got, err, want)
	}
}

func TestLoadTailnetRefusesWhatIsNotSet(t *testing.T) {
	for _, tt := range []struct {
		name, host, login string
		want              []string
	}{
		{"neither", "", "", []string{"MAXOS_TAILSCALE_HOST", "MAXOS_TAILSCALE_LOGIN"}},
		{"no account", "mac-mini.example-tailnet.ts.net", "", []string{"MAXOS_TAILSCALE_LOGIN"}},
		{"an account of spaces", "mac-mini.example-tailnet.ts.net", "   ", []string{"MAXOS_TAILSCALE_LOGIN"}},
		{"no name", "", "you@example.com", []string{"MAXOS_TAILSCALE_HOST"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MAXOS_TAILSCALE_HOST", tt.host)
			t.Setenv("MAXOS_TAILSCALE_LOGIN", tt.login)

			_, err := config.LoadTailnet()

			if err == nil {
				t.Fatal("LoadTailnet took it, want it refused")
			}
			for _, name := range tt.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("err = %q, want it to name %s", err, name)
				}
			}
		})
	}
}

func TestLoadTailnetRefusesANameThatIsNotOfATailnet(t *testing.T) {
	for _, host := range []string{
		"localhost",
		"127.0.0.1",
		"mac-mini",
		"maxos.example.com",
		"mac-mini.example-tailnet.ts.net.evil.example",
		"https://mac-mini.example-tailnet.ts.net",
		"mac-mini.example-tailnet.ts.net:443",
		"mac-mini.example-tailnet.ts.net/app/",
	} {
		t.Run(host, func(t *testing.T) {
			t.Setenv("MAXOS_TAILSCALE_HOST", host)
			t.Setenv("MAXOS_TAILSCALE_LOGIN", "you@example.com")

			_, err := config.LoadTailnet()

			if err == nil || !strings.Contains(err.Error(), "MAXOS_TAILSCALE_HOST") {
				t.Fatalf("LoadTailnet = %v, want it to refuse the name", err)
			}
		})
	}
}

func TestMozeDirIsWhatTheVariableSaysOrUnderTheHome(t *testing.T) {
	t.Run("the variable", func(t *testing.T) {
		t.Setenv("MAXOS_MOZE_DIR", "  /data/moze ")

		got, err := config.MozeDir()

		if err != nil || got != "/data/moze" {
			t.Fatalf("MozeDir = %q, %v, want the directory the variable names", got, err)
		}
	})
	t.Run("not set", func(t *testing.T) {
		t.Setenv("MAXOS_MOZE_DIR", "  ")
		t.Setenv("HOME", "/home/someone")

		got, err := config.MozeDir()

		if err != nil || got != "/home/someone/.config/maxos/moze" {
			t.Fatalf("MozeDir = %q, %v, want the directory under the home", got, err)
		}
	})
}

func TestLoadInvoicesIsThereOnlyWithAKeyAndThenNeedsTheRest(t *testing.T) {
	t.Setenv("MAXOS_INVOS_KEY", "  ")
	t.Setenv("MAXOS_INVOS_ACCOUNT", "")
	t.Setenv("MAXOS_INVOS_SINCE", "")
	if got, ok, err := config.LoadInvoices(); ok || err != nil {
		t.Errorf("LoadInvoices without a key = %+v, %v, %v, want none", got, ok, err)
	}

	// Another secret that was put there by mistake is not taken as a key, and not repeated.
	for _, key := range []string{"sk-ant-secret", "inv_sec ret", "inv_秘密"} {
		t.Setenv("MAXOS_INVOS_KEY", key)
		if _, ok, err := config.LoadInvoices(); ok || err == nil || !strings.Contains(err.Error(), "MAXOS_INVOS_KEY") || strings.Contains(err.Error(), key) {
			t.Errorf("LoadInvoices with %q as the key: %v, %v, want it refused without the value", key, ok, err)
		}
	}

	t.Setenv("MAXOS_INVOS_KEY", " inv_secret \n")
	_, ok, err := config.LoadInvoices()
	if ok || err == nil || !strings.Contains(err.Error(), "MAXOS_INVOS_ACCOUNT") || !strings.Contains(err.Error(), "MAXOS_INVOS_SINCE") || strings.Contains(err.Error(), "inv_secret") {
		t.Errorf("LoadInvoices with a key alone: %v, %v, want both that are missing named, and no key", ok, err)
	}

	t.Setenv("MAXOS_INVOS_ACCOUNT", " 聯邦卡 ")
	t.Setenv("MAXOS_INVOS_SINCE", "11/01")
	if _, ok, err := config.LoadInvoices(); ok || err == nil || !strings.Contains(err.Error(), "MAXOS_INVOS_SINCE") || strings.Contains(err.Error(), "11/01") {
		t.Errorf("LoadInvoices with a day that is none: %v, %v", ok, err)
	}

	t.Setenv("MAXOS_INVOS_SINCE", " 2026-11-01 ")
	got, ok, err := config.LoadInvoices()
	want := config.Invoices{Key: "inv_secret", Account: "聯邦卡", Since: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	if err != nil || !ok || got != want {
		t.Errorf("LoadInvoices = %+v, %v, %v, want %+v", got, ok, err, want)
	}
}
