package mcp

import (
	"context"
	"crypto/subtle"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const maxMCPBodyBytes = 1 << 20 // 1 MiB

// TokenEntry maps one scoped bearer token to one UbyHost workspace owner_user_id.
type TokenEntry struct {
	OwnerID int64
	Secret  string
}

// ParseTokensEnv parses UBYHOST_MCP_TOKENS formatted as "ownerID:secret,ownerID2:secret2".
func ParseTokensEnv(raw string) []TokenEntry {
	var out []TokenEntry
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idx := strings.IndexByte(part, ':')
		if idx <= 0 || idx >= len(part)-1 {
			continue
		}
		uid, err := strconv.ParseInt(strings.TrimSpace(part[:idx]), 10, 64)
		secret := strings.TrimSpace(part[idx+1:])
		if err != nil || uid <= 0 || len(secret) < 16 {
			continue
		}
		out = append(out, TokenEntry{OwnerID: uid, Secret: secret})
	}
	return out
}

// HTTPHandler serves the MCP Streamable HTTP transport at /mcp.
// Dormant (404) unless UBYHOST_MCP_ENABLED is truthy and at least one token source
// (UBYHOST_MCP_TOKENS env, Tokens store, or Server.Pool) is available.
type HTTPHandler struct {
	Server       *Server
	Getenv       func(string) string
	Tokens       TokenStore
	OwnerAllowed func(ctx context.Context, ownerID int64) (bool, error)
}

func (h HTTPHandler) tokenStore() TokenStore {
	if h.Tokens != nil {
		return h.Tokens
	}
	if h.Server != nil && h.Server.Pool != nil {
		return PGTokenStore{Pool: h.Server.Pool}
	}
	return nil
}

func (h HTTPHandler) enabled() bool {
	if h.Getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(h.Getenv("UBYHOST_MCP_ENABLED"))) {
	case "1", "true", "yes", "on":
		return len(ParseTokensEnv(h.Getenv("UBYHOST_MCP_TOKENS"))) > 0 || h.tokenStore() != nil
	}
	return false
}

func (h HTTPHandler) authenticate(r *http.Request) (int64, bool, error) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(auth, "Bearer ") {
		return 0, false, nil
	}
	got := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if got == "" {
		return 0, false, nil
	}
	tokens := ParseTokensEnv(h.Getenv("UBYHOST_MCP_TOKENS"))
	var matchedID int64
	matched := false
	for _, entry := range tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(entry.Secret)) == 1 {
			matchedID = entry.OwnerID
			matched = true
		}
	}
	if matched {
		return matchedID, true, nil
	}
	if store := h.tokenStore(); store != nil {
		ownerID, _, ok, err := AuthenticateBearerWithStore(r.Context(), store, got)
		if err != nil {
			return 0, false, err
		}
		if ok {
			return ownerID, true, nil
		}
	}
	return 0, false, nil
}

func (h HTTPHandler) ownerAllowed(ctx context.Context, ownerID int64) (bool, error) {
	if h.OwnerAllowed != nil {
		return h.OwnerAllowed(ctx, ownerID)
	}
	var pool *pgxpool.Pool
	if h.Server != nil {
		pool = h.Server.Pool
	}
	return OwnerAllowed(ctx, pool, h.Getenv, ownerID)
}

func (h HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.enabled() {
		http.NotFound(w, r)
		return
	}
	ownerID, ok, err := h.authenticate(r)
	if err != nil {
		slog.Error("mcp http auth error", "err", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"internal_error"}`)
		return
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="ubyhost-mcp"`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
		return
	}
	allowed, err := h.ownerAllowed(r.Context(), ownerID)
	if err != nil {
		slog.Error("mcp http plan check error", "owner_id", ownerID, "err", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"internal_error"}`)
		return
	}
	if !allowed {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"plan_required","message":"MCP requires the Max plan"}`)
		return
	}

	switch r.Method {
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, maxMCPBodyBytes))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		resp, hasReply := h.Server.HandleRPC(r.Context(), ownerID, body)
		slog.Info("mcp http call", "owner_id", ownerID, "bytes_in", len(body), "bytes_out", len(resp))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("MCP-Protocol-Version", ProtocolVersion)
		if !hasReply {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resp)
	case http.MethodGet:
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	default:
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
