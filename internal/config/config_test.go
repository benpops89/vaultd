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

func TestLoadSnakeCaseKeys(t *testing.T) {
	// Regression: snake_case TOML keys must decode into struct fields
	// (requires explicit toml tags; field-name matching ignores underscores).
	path := writeTemp(t, "full.toml", `
[server]
host = "0.0.0.0"
port = 9000

[vault]
path = "/v"
include_folders = ["Areas"]
extensions = [".md", ".txt"]

[index]
chunk_chars = 1000
overlap_chars = 50
whole_note_max = 2000

[embedding]
provider = "openai"
model = "text-embedding-3-small"
base_url = "http://10.0.1.200:11434"
vector_size = 1536
sparse = false
api_key = "sk-x"

[qdrant]
url = "http://qdrant:6334"
collection = "custom"

[storage]
registry = "/tmp/reg.db"

[[agents]]
id = "claude"
token = "tok"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != "0.0.0.0" || cfg.Server.Port != 9000 {
		t.Errorf("server = %+v", cfg.Server)
	}
	if len(cfg.Vault.IncludeFolders) != 1 || cfg.Vault.IncludeFolders[0] != "Areas" {
		t.Errorf("include_folders lost: %v", cfg.Vault.IncludeFolders)
	}
	if len(cfg.Vault.Extensions) != 2 {
		t.Errorf("extensions lost: %v", cfg.Vault.Extensions)
	}
	if cfg.Index.ChunkChars != 1000 || cfg.Index.OverlapChars != 50 || cfg.Index.WholeNoteMax != 2000 {
		t.Errorf("index keys lost: %+v", cfg.Index)
	}
	if cfg.Embedding.BaseURL != "http://10.0.1.200:11434" || cfg.Embedding.VectorSize != 1536 || cfg.Embedding.Sparse {
		t.Errorf("embedding keys lost: %+v", cfg.Embedding)
	}
	if cfg.Qdrant.URL != "http://qdrant:6334" || cfg.Qdrant.Collection != "custom" {
		t.Errorf("qdrant keys lost: %+v", cfg.Qdrant)
	}
	if cfg.Storage.Registry != "/tmp/reg.db" {
		t.Errorf("registry lost: %+v", cfg.Storage)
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
