package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadMinimalDefaults(t *testing.T) {
	path := writeTemp(t, "minimal.toml", `
[vault]
path = "/tmp/vault"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 8377 {
		t.Errorf("default port = %d, want 8377", cfg.Server.Port)
	}
	if cfg.Index.ChunkChars != 4000 || cfg.Index.OverlapChars != 200 || cfg.Index.WholeNoteMax != 8000 {
		t.Errorf("index defaults wrong: %+v", cfg.Index)
	}
	if cfg.Embedding.Provider != "ollama" || cfg.Embedding.VectorSize != 768 {
		t.Errorf("embedding defaults wrong: %+v", cfg.Embedding)
	}
	if cfg.Qdrant.Collection != "vaultd" {
		t.Errorf("collection = %q, want vaultd", cfg.Qdrant.Collection)
	}
	if len(cfg.Vault.Extensions) != 1 || cfg.Vault.Extensions[0] != ".md" {
		t.Errorf("extensions default wrong: %v", cfg.Vault.Extensions)
	}
}

func TestEnvOverridesAndAgentTokens(t *testing.T) {
	t.Setenv("VAULTD_QDRANT_URL", "http://127.0.0.1:9999")
	t.Setenv("VAULTD_EMBEDDING_API_KEY", "sk-secret")
	t.Setenv("VAULTD_TOKEN_CLAUDE", "tok-abc")
	path := writeTemp(t, "cfg.toml", `
[vault]
path = "/tmp/vault"

[[agents]]
id = "claude"
token = "env:VAULTD_TOKEN_CLAUDE"

[[agents]]
id = "pi"
token = "inline-tok"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Qdrant.URL != "http://127.0.0.1:9999" {
		t.Errorf("qdrant url = %q, want env override", cfg.Qdrant.URL)
	}
	if cfg.Embedding.APIKey != "sk-secret" {
		t.Errorf("api key = %q, want env override", cfg.Embedding.APIKey)
	}
	tokens := cfg.AgentTokens()
	if tokens["claude"] != "tok-abc" {
		t.Errorf("claude token = %q, want tok-abc (env resolution)", tokens["claude"])
	}
	if tokens["pi"] != "inline-tok" {
		t.Errorf("pi token = %q, want inline-tok", tokens["pi"])
	}
}

func TestValidateRelPath(t *testing.T) {
	vc := VaultConfig{Path: "/v", IncludeFolders: []string{"Areas", "Projects"}, Extensions: []string{".md"}}
	ok := []string{"Areas/Vitality/Running.md", "Projects/x.md"}
	bad := []string{"", "Areas/x.txt", "Notes/x.md", "/etc/passwd", "Areas/../../x.md", "Areas/x.md.tmp"}
	for _, p := range ok {
		if err := ValidateRelPath(vc, p); err != nil {
			t.Errorf("ValidateRelPath(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range bad {
		if err := ValidateRelPath(vc, p); err == nil {
			t.Errorf("ValidateRelPath(%q) = nil, want error", p)
		}
	}
}

func TestLoadValidationErrors(t *testing.T) {
	path := writeTemp(t, "bad.toml", `
[vault]
path = ""
`)
	if _, err := Load(path); err == nil {
		t.Error("expected error for empty vault path, got nil")
	}
}
