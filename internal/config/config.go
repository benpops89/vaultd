// Package config loads and validates vaultd configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Server    ServerConfig
	Vault     VaultConfig
	Index     IndexConfig
	Embedding EmbeddingConfig
	Qdrant    QdrantConfig
	Storage   StorageConfig
	Agents    []AgentConfig
}

type ServerConfig struct {
	Host string `toml:"host"`
	Port int    `toml:"port"`
}

type VaultConfig struct {
	Path           string   `toml:"path"`
	IncludeFolders []string `toml:"include_folders"`
	Extensions     []string `toml:"extensions"`
}

type IndexConfig struct {
	ChunkChars   int `toml:"chunk_chars"`
	OverlapChars int `toml:"overlap_chars"`
	WholeNoteMax int `toml:"whole_note_max"`
}

type EmbeddingConfig struct {
	Provider   string `toml:"provider"`
	Model      string `toml:"model"`
	BaseURL    string `toml:"base_url"`
	VectorSize int    `toml:"vector_size"`
	Sparse     bool   `toml:"sparse"`
	APIKey     string `toml:"api_key"`
}

type QdrantConfig struct {
	URL        string `toml:"url"`
	Collection string `toml:"collection"`
}

type StorageConfig struct {
	Registry string `toml:"registry"`
}

type AgentConfig struct {
	ID    string `toml:"id"`
	Token string `toml:"token"`
}

var ErrInvalidPath = errors.New("path is not a valid vault-relative note path")

// Load reads TOML, applies defaults and env overrides, then validates.
func Load(path string) (*Config, error) {
	cfg := &Config{}
	if _, err := toml.DecodeFile(path, cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	cfg.applyDefaults()
	cfg.applyEnv()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Server.Host == "" {
		c.Server.Host = "127.0.0.1"
	}
	if c.Server.Port == 0 {
		c.Server.Port = 8377
	}
	if c.Index.ChunkChars == 0 {
		c.Index.ChunkChars = 4000
	}
	if c.Index.OverlapChars == 0 {
		c.Index.OverlapChars = 200
	}
	if c.Index.WholeNoteMax == 0 {
		c.Index.WholeNoteMax = 8000
	}
	if c.Embedding.Provider == "" {
		c.Embedding.Provider = "ollama"
	}
	if c.Embedding.Model == "" {
		c.Embedding.Model = "nomic-embed-text"
	}
	if c.Embedding.BaseURL == "" {
		c.Embedding.BaseURL = "http://127.0.0.1:11434"
	}
	if c.Embedding.VectorSize == 0 {
		c.Embedding.VectorSize = 768
	}
	if c.Qdrant.URL == "" {
		c.Qdrant.URL = "http://127.0.0.1:6334"
	}
	if c.Qdrant.Collection == "" {
		c.Qdrant.Collection = "vaultd"
	}
	if c.Storage.Registry == "" {
		c.Storage.Registry = filepath.Join(os.Getenv("HOME"), ".local", "state", "vaultd", "registry.db")
	}
	if len(c.Vault.Extensions) == 0 {
		c.Vault.Extensions = []string{".md"}
	}
}

func (c *Config) applyEnv() {
	if v := os.Getenv("VAULTD_QDRANT_URL"); v != "" {
		c.Qdrant.URL = v
	}
	if v := os.Getenv("VAULTD_EMBEDDING_API_KEY"); v != "" {
		c.Embedding.APIKey = v
	}
}

func (c *Config) validate() error {
	if c.Vault.Path == "" {
		return errors.New("config: vault.path is required")
	}
	if c.Embedding.Provider != "ollama" && c.Embedding.Provider != "openai" {
		return fmt.Errorf("config: unsupported embedding provider %q", c.Embedding.Provider)
	}
	if c.Embedding.VectorSize <= 0 {
		return errors.New("config: embedding.vector_size must be > 0")
	}
	seen := map[string]bool{}
	for _, a := range c.Agents {
		if a.ID == "" || a.Token == "" {
			return errors.New("config: each agent needs id and token")
		}
		if seen[a.ID] {
			return fmt.Errorf("config: duplicate agent id %q", a.ID)
		}
		seen[a.ID] = true
	}
	return nil
}

// AgentTokens resolves agent tokens: "env:VAR" refs and VAULTD_TOKEN_<ID> lookups.
func (c *Config) AgentTokens() map[string]string {
	out := map[string]string{}
	for _, a := range c.Agents {
		tok := a.Token
		if strings.HasPrefix(tok, "env:") {
			tok = os.Getenv(strings.TrimPrefix(tok, "env:"))
		}
		if tok == "" {
			tok = os.Getenv("VAULTD_TOKEN_" + strings.ToUpper(a.ID))
		}
		out[a.ID] = tok
	}
	return out
}

// ValidateRelPath checks a vault-relative path against the folder/extension allowlist.
func ValidateRelPath(vc VaultConfig, rel string) error {
	if rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return ErrInvalidPath
	}
	rel = filepath.ToSlash(rel)
	extOK := false
	for _, e := range vc.Extensions {
		if strings.HasSuffix(rel, e) {
			extOK = true
			break
		}
	}
	if !extOK {
		return fmt.Errorf("%w: extension not allowed", ErrInvalidPath)
	}
	if len(vc.IncludeFolders) > 0 {
		top := strings.SplitN(rel, "/", 2)[0]
		in := false
		for _, f := range vc.IncludeFolders {
			if top == f {
				in = true
				break
			}
		}
		if !in {
			return fmt.Errorf("%w: folder %q not in include list", ErrInvalidPath, top)
		}
	}
	return nil
}

func (c *Config) VaultRoot() string { return c.Vault.Path }
