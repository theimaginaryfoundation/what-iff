package server

import (
	"testing"
	"time"
)

func TestNewConfig_SignupPolicy(t *testing.T) {
	t.Run("unset accepts everyone", func(t *testing.T) {
		t.Setenv("SIGNUP_ALLOWED_DOMAINS", "")
		c := NewConfig()
		if c.SignupPolicyErr != nil || c.SignupPolicy.Restricted() {
			t.Fatalf("policy = %v, err = %v; want unrestricted", c.SignupPolicy.Domains(), c.SignupPolicyErr)
		}
	})
	t.Run("domains", func(t *testing.T) {
		t.Setenv("SIGNUP_ALLOWED_DOMAINS", "Example.com, @example.org")
		c := NewConfig()
		if c.SignupPolicyErr != nil {
			t.Fatal(c.SignupPolicyErr)
		}
		if !c.SignupPolicy.Allows("dee@example.org") || c.SignupPolicy.Allows("dee@other.test") {
			t.Fatalf("policy = %v", c.SignupPolicy.Domains())
		}
	})
	t.Run("invalid value is reported, not ignored", func(t *testing.T) {
		t.Setenv("SIGNUP_ALLOWED_DOMAINS", "someone@example.com")
		if NewConfig().SignupPolicyErr == nil {
			t.Fatal("an address in place of a domain must be an error, so the server refuses to start")
		}
	})
	t.Run("ALLOWED_EMAILS no longer restricts", func(t *testing.T) {
		t.Setenv("SIGNUP_ALLOWED_DOMAINS", "")
		t.Setenv("ALLOWED_EMAILS", "only@example.com")
		if NewConfig().SignupPolicy.Restricted() {
			t.Fatal("ALLOWED_EMAILS is retired; it must not become a policy")
		}
	})
}

func TestNewConfig_ProviderConnectionsPublicOnly(t *testing.T) {
	for value, want := range map[string]bool{
		"": false, "false": false, "FALSE": false, "0": false, "off": false, "no": false,
		"true": true, " TRUE ": true, "True": true, "1": true, "on": true, "yes": true,
	} {
		t.Setenv("PROVIDER_CONNECTIONS_PUBLIC_ONLY", value)
		c := NewConfig()
		if c.ProviderConnectionsPublicOnlyErr != nil || c.ProviderConnectionsPublicOnly != want {
			t.Errorf("%q = %v, err %v; want %v", value, c.ProviderConnectionsPublicOnly, c.ProviderConnectionsPublicOnlyErr, want)
		}
	}
	for _, value := range []string{"ture", "enabled", "2"} {
		t.Setenv("PROVIDER_CONNECTIONS_PUBLIC_ONLY", value)
		if NewConfig().ProviderConnectionsPublicOnlyErr == nil {
			t.Errorf("%q must be an error, so the server refuses to start", value)
		}
	}
}

func TestNewConfig_Environment(t *testing.T) {
	t.Run("uses ENV when set", func(t *testing.T) {
		t.Setenv("ENV", "Prod")

		config := NewConfig()
		if config.Environment != "prod" {
			t.Fatalf("expected environment %q, got %q", "prod", config.Environment)
		}
	})

	t.Run("ignores legacy ENVIRONMENT variable", func(t *testing.T) {
		t.Setenv("ENV", "")
		t.Setenv("ENVIRONMENT", "Production")

		config := NewConfig()
		if config.Environment != "development" {
			t.Fatalf("expected environment %q, got %q", "development", config.Environment)
		}
	})

	t.Run("defaults to development", func(t *testing.T) {
		t.Setenv("ENV", "")

		config := NewConfig()
		if config.Environment != "development" {
			t.Fatalf("expected environment %q, got %q", "development", config.Environment)
		}
	})
}

func TestNewConfig_ExplicitEnvGating(t *testing.T) {
	tests := []struct {
		name              string
		env               map[string]string
		wantExplicit      bool
		wantConflict      bool
		wantExplicitLocal bool
		wantLLMBackend    string
	}{
		{
			name:              "unset ENV defaults to development but is not explicit",
			env:               map[string]string{"ENV": "", "ENVIRONMENT": ""},
			wantExplicit:      false,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "explicit development is local",
			env:               map[string]string{"ENV": "development", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "explicit test is local",
			env:               map[string]string{"ENV": "test", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "explicit local is local",
			env:               map[string]string{"ENV": "local", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "explicit production is not local",
			env:               map[string]string{"ENV": "production", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "unknown explicit value is treated as non-local",
			env:               map[string]string{"ENV": "staging-oops", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "legacy ENVIRONMENT alias counts as explicit",
			env:               map[string]string{"ENV": "", "ENVIRONMENT": "test"},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "legacy ENVIRONMENT=production alone does not open the local gates",
			env:               map[string]string{"ENV": "", "ENVIRONMENT": "production"},
			wantExplicit:      false,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "legacy ENVIRONMENT=staging alone does not open the local gates",
			env:               map[string]string{"ENV": "", "ENVIRONMENT": "staging"},
			wantExplicit:      false,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "conflicting ENV and ENVIRONMENT flags conflict and disables local",
			env:               map[string]string{"ENV": "production", "ENVIRONMENT": "development"},
			wantExplicit:      true,
			wantConflict:      true,
			wantExplicitLocal: false,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "agreeing ENV and ENVIRONMENT are not a conflict",
			env:               map[string]string{"ENV": "test", "ENVIRONMENT": "test"},
			wantExplicit:      true,
			wantConflict:      false,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
		{
			name:              "LLM_BACKEND parsed independently of gating",
			env:               map[string]string{"ENV": "test", "ENVIRONMENT": "", "LLM_BACKEND": "mock"},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "mock",
		},
		{
			name:              "unset LLM_BACKEND defaults to vendor",
			env:               map[string]string{"ENV": "test", "ENVIRONMENT": ""},
			wantExplicit:      true,
			wantExplicitLocal: true,
			wantLLMBackend:    "vendor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LLM_BACKEND", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			cfg := NewConfig()
			if cfg.EnvironmentExplicit != tt.wantExplicit {
				t.Errorf("EnvironmentExplicit = %v, want %v", cfg.EnvironmentExplicit, tt.wantExplicit)
			}
			if cfg.EnvironmentConflict != tt.wantConflict {
				t.Errorf("EnvironmentConflict = %v, want %v", cfg.EnvironmentConflict, tt.wantConflict)
			}
			if cfg.IsExplicitLocalEnv() != tt.wantExplicitLocal {
				t.Errorf("IsExplicitLocalEnv() = %v, want %v", cfg.IsExplicitLocalEnv(), tt.wantExplicitLocal)
			}
			if cfg.LLMBackend != tt.wantLLMBackend {
				t.Errorf("LLMBackend = %v, want %v", cfg.LLMBackend, tt.wantLLMBackend)
			}
		})
	}
}

func TestNewConfig_MockLLMOptions(t *testing.T) {
	t.Setenv("ENV", "test")
	t.Setenv("LLM_BACKEND", "mock")
	t.Setenv("MOCK_LLM_MODE", "Fixed")
	t.Setenv("MOCK_LLM_FIXED_RESPONSES", "first reply| second reply |")
	t.Setenv("MOCK_LLM_STREAM_DELAY_MS", "25")

	cfg := NewConfig()
	if cfg.MockLLMMode != "fixed" {
		t.Errorf("MockLLMMode = %q, want %q", cfg.MockLLMMode, "fixed")
	}
	if len(cfg.MockLLMFixedResponses) != 2 || cfg.MockLLMFixedResponses[0] != "first reply" || cfg.MockLLMFixedResponses[1] != "second reply" {
		t.Errorf("MockLLMFixedResponses = %v", cfg.MockLLMFixedResponses)
	}
	if cfg.MockLLMStreamDelay != 25*time.Millisecond {
		t.Errorf("MockLLMStreamDelay = %v", cfg.MockLLMStreamDelay)
	}
}

func TestNewConfig_LLMCallTimeouts(t *testing.T) {
	tests := []struct {
		name                string
		request, stream     string
		idle                string
		wantReq, wantStream time.Duration
		wantIdle            time.Duration
	}{
		{"unset uses defaults", "", "", "", 10 * time.Minute, 30 * time.Minute, 5 * time.Minute},
		{"overrides", "90s", "45m", "2m", 90 * time.Second, 45 * time.Minute, 2 * time.Minute},
		{"zero disables", "0", "0s", "0", 0, 0, 0},
		{"invalid or negative keeps default", "soon", "-1m", "5", 10 * time.Minute, 30 * time.Minute, 5 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LLM_REQUEST_TIMEOUT", tt.request)
			t.Setenv("LLM_STREAM_TIMEOUT", tt.stream)
			t.Setenv("LLM_STREAM_IDLE_TIMEOUT", tt.idle)

			cfg := NewConfig()
			if cfg.LLMRequestTimeout != tt.wantReq || cfg.LLMStreamTimeout != tt.wantStream || cfg.LLMStreamIdleTimeout != tt.wantIdle {
				t.Errorf("timeouts = %v/%v/%v, want %v/%v/%v", cfg.LLMRequestTimeout, cfg.LLMStreamTimeout,
					cfg.LLMStreamIdleTimeout, tt.wantReq, tt.wantStream, tt.wantIdle)
			}
		})
	}
}

func TestNewConfig_ClientIPHeader(t *testing.T) {
	for raw, want := range map[string]struct {
		header string
		direct bool
	}{
		"":                            {"", false},
		" CloudFront-Viewer-Address ": {"CloudFront-Viewer-Address", false},
		"none":                        {"", true},
		"None":                        {"", true},
	} {
		t.Setenv("CLIENT_IP_HEADER", raw)
		c := NewConfig()
		if c.ClientIPHeader != want.header || c.ClientIPDirect != want.direct {
			t.Errorf("CLIENT_IP_HEADER=%q: header %q, direct %v; want %q, %v", raw, c.ClientIPHeader, c.ClientIPDirect, want.header, want.direct)
		}
	}
}
