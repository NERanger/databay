package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Role represents caller authorization level.
type Role int

const (
	RoleNone Role = iota
	RoleRead
	RoleWrite
)

// String returns the lowercase role name ("none", "read", or "write").
func (r Role) String() string {
	switch r {
	case RoleRead:
		return "read"
	case RoleWrite:
		return "write"
	default:
		return "none"
	}
}

type roleContextKey struct{}

// AuthConfig controls bearer authentication and MCP Origin validation.
type AuthConfig struct {
	ReadTokens          []string
	WriteTokens         []string
	AllowInsecureNoAuth bool
	AllowedOrigins      []string
}

// ValidateBindSecurity refuses to bind non-loopback addresses without authentication
// unless AllowInsecureNoAuth is explicitly set.
func ValidateBindSecurity(listenAddr string, cfg AuthConfig) error {
	if len(cfg.ReadTokens) > 0 || len(cfg.WriteTokens) > 0 || cfg.AllowInsecureNoAuth {
		return nil
	}
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listenAddr, err)
	}
	if isLoopbackHost(host) {
		return nil
	}
	return errors.New("refusing non-loopback bind without --token/--read-token (pass --allow-insecure-no-auth to override)")
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (c AuthConfig) noAuthEnabled() bool {
	return len(c.ReadTokens) == 0 && len(c.WriteTokens) == 0
}

func (c AuthConfig) authenticate(r *http.Request) Role {
	if c.noAuthEnabled() {
		if c.AllowInsecureNoAuth || isLoopbackRemote(r.RemoteAddr) {
			return RoleWrite
		}
		return RoleNone
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(authz) <= len(prefix) || !strings.EqualFold(authz[:len(prefix)], prefix) {
		return RoleNone
	}
	tok := strings.TrimSpace(authz[len(prefix):])
	for _, wt := range c.WriteTokens {
		if wt != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(wt)) == 1 {
			return RoleWrite
		}
	}
	for _, rt := range c.ReadTokens {
		if rt != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(rt)) == 1 {
			return RoleRead
		}
	}
	return RoleNone
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return isLoopbackHost(host)
}

func roleFromContext(ctx context.Context) Role {
	if v, ok := ctx.Value(roleContextKey{}).(Role); ok {
		return v
	}
	return RoleNone
}

func (c AuthConfig) requireRole(minRole Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := c.authenticate(r)
		if role == RoleNone {
			w.Header().Set("WWW-Authenticate", `Bearer realm="databay"`)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if role < minRole {
			writeError(w, http.StatusForbidden, "write token required")
			return
		}
		w.Header().Set("X-Databay-Role", role.String())
		ctx := context.WithValue(r.Context(), roleContextKey{}, role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (c AuthConfig) requireOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && !originAllowed(origin, c.AllowedOrigins) {
			writeError(w, http.StatusForbidden, "disallowed Origin header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func originAllowed(origin string, allowList []string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	if len(allowList) == 0 {
		host := strings.ToLower(u.Hostname())
		return (u.Scheme == "http" || u.Scheme == "https") &&
			(host == "localhost" || host == "127.0.0.1" || host == "::1")
	}
	normOrigin := strings.ToLower(u.Scheme + "://" + u.Host)
	for _, entry := range allowList {
		e := strings.ToLower(strings.TrimSpace(entry))
		if e == "" {
			continue
		}
		if e == "*" || e == normOrigin {
			return true
		}
		if strings.HasSuffix(e, ":*") {
			prefix := strings.TrimSuffix(e, ":*")
			if strings.ToLower(u.Scheme+"://"+u.Hostname()) == prefix {
				return true
			}
		}
	}
	return false
}
