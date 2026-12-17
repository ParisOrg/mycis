package httpui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
)

const (
	csrfTokenSessionKey = "csrf_token"
	csrfTokenFieldName  = "csrf_token"
	csrfSecretLen       = 32
)

func (s *Server) protectCSRF(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		switch c.Request().Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			return next(c)
		}

		session, err := s.session(c)
		if err != nil {
			return c.String(http.StatusForbidden, http.StatusText(http.StatusForbidden))
		}

		expected, _ := session.Values[csrfTokenSessionKey].(string)
		if expected == "" {
			return c.String(http.StatusForbidden, http.StatusText(http.StatusForbidden))
		}

		provided := strings.TrimSpace(c.Request().Header.Get("X-CSRF-Token"))
		if provided == "" {
			if err := c.Request().ParseForm(); err != nil {
				return c.String(http.StatusBadRequest, http.StatusText(http.StatusBadRequest))
			}
			provided = strings.TrimSpace(c.Request().PostForm.Get(csrfTokenFieldName))
		}

		if !validCSRFToken(expected, provided) {
			return c.String(http.StatusForbidden, http.StatusText(http.StatusForbidden))
		}

		return next(c)
	}
}

func ensureCSRFToken(session *sessions.Session) (string, bool) {
	changed := false
	secret, _ := session.Values[csrfTokenSessionKey].(string)
	secretBytes, err := decodeCSRFSecret(secret)
	if err != nil {
		secret, err = newCSRFToken()
		if err != nil {
			return "", false
		}
		secretBytes, err = decodeCSRFSecret(secret)
		if err != nil {
			return "", false
		}
		session.Values[csrfTokenSessionKey] = secret
		changed = true
	}

	masked, err := maskCSRFToken(secretBytes)
	if err != nil {
		return "", changed
	}
	return masked, changed
}

func newCSRFToken() (string, error) {
	buf := make([]byte, csrfSecretLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func decodeCSRFSecret(encoded string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(raw) != csrfSecretLen {
		return nil, http.ErrNoCookie
	}
	return raw, nil
}

func maskCSRFToken(secret []byte) (string, error) {
	if len(secret) != csrfSecretLen {
		return "", http.ErrNoCookie
	}
	masked := make([]byte, csrfSecretLen*2)
	if _, err := rand.Read(masked[:csrfSecretLen]); err != nil {
		return "", err
	}
	for i := range csrfSecretLen {
		masked[csrfSecretLen+i] = secret[i] ^ masked[i]
	}
	return base64.RawURLEncoding.EncodeToString(masked), nil
}

func validCSRFToken(expected, provided string) bool {
	expectedBytes, err := decodeCSRFSecret(expected)
	if err != nil {
		return false
	}
	providedBytes, err := base64.RawURLEncoding.DecodeString(provided)
	if err != nil || len(providedBytes) != csrfSecretLen*2 {
		return false
	}
	var unmasked [csrfSecretLen]byte
	for i := range csrfSecretLen {
		unmasked[i] = providedBytes[i] ^ providedBytes[csrfSecretLen+i]
	}
	return subtle.ConstantTimeCompare(expectedBytes, unmasked[:]) == 1
}
