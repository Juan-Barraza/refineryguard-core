package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/auth"
)

type Sessions struct {
	auth   *auth.Service
	secure bool
	origin string
}

func NewSessions(service *auth.Service, secureCookie bool, origin string) *Sessions {
	return &Sessions{auth: service, secure: secureCookie, origin: origin}
}

type sessionKey struct{}
type requestSession struct {
	token   string
	profile auth.Profile
}

func readCookie(r *http.Request) string {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (s *Sessions) cookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: value, Path: "/api/v1", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.secure || r.TLS != nil, MaxAge: maxAge,
	})
}

func (s *Sessions) allowOrigin(r *http.Request) bool {
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		return false
	}
	value := r.Header.Get("Origin")
	if value == s.origin && s.origin != "" {
		return true
	}
	if value == "" {
		return true // Direct API clients may omit Origin.
	}
	origin, err := url.Parse(value)
	scheme := "http"
	if s.secure || r.TLS != nil {
		scheme = "https"
	}
	return err == nil && origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host) &&
		origin.User == nil && origin.Path == "" && origin.RawQuery == "" && origin.Fragment == ""
}

func (s *Sessions) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.auth == nil {
		writeError(w, 503, "AUTH_UNAVAILABLE", "El inicio de sesión no está disponible.", nil)
		return
	}
	if !s.allowOrigin(r) {
		writeError(w, 403, "ORIGIN_FORBIDDEN", "El origen de la solicitud no está permitido.", nil)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, "INVALID_CONTENT_TYPE", "Envía application/json.", nil)
		return
	}
	var body struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		strings.TrimSpace(body.Identifier) == "" || len(body.Identifier) > 254 ||
		body.Password == "" || len(body.Password) > auth.MaxPasswordBytes {
		writeError(w, 422, "INVALID_LOGIN", "Indica identificador y contraseña válidos.", nil)
		return
	}

	// Trust the socket peer, not a client-supplied forwarding header.
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = "unknown"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	token, profile, err := s.auth.Login(ctx, body.Identifier, body.Password, peer, readCookie(r))
	var rate auth.RateLimitError
	switch {
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(rate.RetryAfter))
		writeError(w, 429, "LOGIN_RATE_LIMIT", "Demasiados intentos de inicio de sesión.", nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, 401, "INVALID_CREDENTIALS", "Credenciales inválidas.", nil)
	case err != nil:
		writeError(w, 503, "AUTH_UNAVAILABLE", "No se pudo iniciar sesión.", err)
	default:
		s.cookie(w, r, token, int(auth.SessionTTL.Seconds()))
		writeJSON(w, 200, profile)
	}
}

func (s *Sessions) Require(permission string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token := readCookie(r)
		if token == "" {
			writeError(w, 401, "SESSION_REQUIRED", "Inicia sesión para continuar.", nil)
			return
		}
		if s.auth == nil {
			writeError(w, 503, "AUTH_UNAVAILABLE", "La sesión no se puede validar.", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		profile, err := s.auth.Profile(ctx, token)
		cancel()
		if errors.Is(err, auth.ErrInvalidSession) {
			writeError(w, 401, "INVALID_SESSION", "La sesión es inválida o está vencida.", nil)
			return
		}
		if err != nil {
			writeError(w, 503, "AUTH_UNAVAILABLE", "La sesión no se puede validar.", err)
			return
		}
		if permission != "" && !profile.Can(permission) {
			writeError(w, 403, "PERMISSION_DENIED", "No tienes permiso para esta operación.", nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, requestSession{token: token, profile: profile})))
	}
}

func (s *Sessions) RequireMutation(permission string, next http.HandlerFunc) http.HandlerFunc {
	return s.Require(permission, func(w http.ResponseWriter, r *http.Request) {
		current := r.Context().Value(sessionKey{}).(requestSession)
		if !s.allowOrigin(r) || !auth.VerifyCSRF(current.profile, r.Header.Get("X-CSRF-Token")) {
			writeError(w, 403, "CSRF_INVALID", "La solicitud necesita un token CSRF válido.", nil)
			return
		}
		next(w, r)
	})
}

func (s *Sessions) Me(w http.ResponseWriter, r *http.Request) {
	current := r.Context().Value(sessionKey{}).(requestSession)
	writeJSON(w, 200, current.profile)
}

func (s *Sessions) Logout(w http.ResponseWriter, r *http.Request) {
	current := r.Context().Value(sessionKey{}).(requestSession)
	if !s.allowOrigin(r) || !auth.VerifyCSRF(current.profile, r.Header.Get("X-CSRF-Token")) {
		writeError(w, 403, "CSRF_INVALID", "La solicitud necesita un token CSRF válido.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.auth.Revoke(ctx, current.token); err != nil {
		writeError(w, 503, "AUTH_UNAVAILABLE", "No se pudo revocar la sesión.", err)
		return
	}
	s.cookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
