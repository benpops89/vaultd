// Package api exposes the vaultd HTTP API (write, read, search, delete, health).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"vaultd/internal/config"
	"vaultd/internal/frontmatter"
	"vaultd/internal/indexer"
	"vaultd/internal/vectordb"
)

type errBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	b := errBody{}
	b.Error.Code = code
	b.Error.Message = msg
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(b)
}

// NewServer wires routes with bearer-token auth. agentTokens maps token -> agent id.
func NewServer(cfg *config.Config, ix *indexer.Indexer, agentTokens map[string]string) http.Handler {
	byToken := map[string]string{}
	for id, tok := range agentTokens {
		byToken[tok] = id
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/notes", handleWrite(cfg, ix))
	mux.HandleFunc("GET /v1/notes/{path...}", handleRead(cfg))
	mux.HandleFunc("DELETE /v1/notes/{path...}", handleDelete(cfg, ix))
	mux.HandleFunc("POST /v1/search", handleSearch(ix))
	mux.HandleFunc("GET /v1/health", handleHealth(ix))
	return authMiddleware(byToken, mux)
}

func authMiddleware(byToken map[string]string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok || tok == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		agentID, ok := byToken[tok]
		if !ok {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "invalid token")
			return
		}
		next.ServeHTTP(w, r.WithContext(contextWithAgent(r.Context(), agentID)))
	})
}

type ctxKey int

const agentKey ctxKey = 0

func contextWithAgent(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, agentKey, id)
}

func agentID(r *http.Request) string {
	if v, ok := r.Context().Value(agentKey).(string); ok {
		return v
	}
	return ""
}

func handleWrite(cfg *config.Config, ix *indexer.Indexer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path     string              `json:"path"`
			Content  string              `json:"content"`
			Metadata indexer.NoteMetadata `json:"metadata"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		indexed, err := ix.WriteNote(r.Context(), req.Path, req.Content, req.Metadata, agentID(r))
		if errors.Is(err, indexer.ErrOwnership) {
			writeErr(w, http.StatusForbidden, "ownership_violation", err.Error())
			return
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"path": req.Path, "indexed": indexed})
	}
}

func handleRead(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rel := r.PathValue("path")
		if err := config.ValidateRelPath(cfg.Vault, rel); err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		data, err := os.ReadFile(filepath.Join(cfg.Vault.Path, filepath.FromSlash(rel)))
		if err != nil {
			if os.IsNotExist(err) {
				writeErr(w, http.StatusNotFound, "not_found", "note not found")
				return
			}
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"path": rel, "content": string(data)})
	}
}

func handleDelete(cfg *config.Config, ix *indexer.Indexer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rel := r.PathValue("path")
		if err := config.ValidateRelPath(cfg.Vault, rel); err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		abs := filepath.Join(cfg.Vault.Path, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			if os.IsNotExist(err) {
				writeErr(w, http.StatusNotFound, "not_found", "note not found")
				return
			}
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		fm, _, err := frontmatter.Parse(data)
		if err != nil || fm.GeneratedBy == "" {
			writeErr(w, http.StatusForbidden, "ownership_violation", "only AI-owned notes can be deleted")
			return
		}
		if err := os.Remove(abs); err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		if err := ix.RemovePath(r.Context(), rel); err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"path": rel, "deleted": true})
	}
}

func handleSearch(ix *indexer.Indexer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query   string                `json:"query"`
			TopK    int                   `json:"top_k"`
			Filters vectordb.SearchFilter `json:"filters"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if req.Query == "" {
			writeErr(w, http.StatusBadRequest, "bad_request", "query is required")
			return
		}
		if req.TopK <= 0 || req.TopK > 100 {
			req.TopK = 10
		}
		res, err := ix.Search(r.Context(), req.Query, req.Filters, req.TopK)
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "index_unavailable", err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"results": res})
	}
}

func handleHealth(ix *indexer.Indexer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		embedOK, storeOK, _, _ := ix.Ping(r.Context())
		status := http.StatusOK
		body := map[string]any{"status": "ok", "qdrant": "ok", "embedding": "ok"}
		if !embedOK {
			body["embedding"] = "down"
			status = http.StatusServiceUnavailable
		}
		if !storeOK {
			body["qdrant"] = "down"
			status = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
}
