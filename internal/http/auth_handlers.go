package httpui

import (
	"net/http"
	"strings"

	"github.com/gorilla/sessions"
	"github.com/labstack/echo/v5"
)

const loginEmailSessionKey = "login_email"

func (s *Server) handleRoot(c *echo.Context) error {
	if s.currentUser(c) != nil {
		return c.Redirect(http.StatusSeeOther, "/dashboard")
	}
	return c.Redirect(http.StatusSeeOther, "/login")
}

func (s *Server) loginPage(c *echo.Context) error {
	if s.currentUser(c) != nil {
		return c.Redirect(http.StatusSeeOther, "/dashboard")
	}
	session, _ := s.session(c)
	var email string
	var dirty bool
	if session != nil {
		values, changed := popSessionStringsFromSession(session, loginEmailSessionKey)
		email = values[loginEmailSessionKey]
		dirty = changed
	}
	base := s.baseDataWithSession(c, session, dirty, "Sign In", "")
	errorMessage, remainingFlashes := extractFirstFlash(base.Flashes, "error")
	base.Flashes = remainingFlashes
	return s.render(c, "login", LoginPageData{
		BaseData:     base,
		Email:        email,
		ErrorMessage: errorMessage,
	})
}

func (s *Server) loginPost(c *echo.Context) error {
	form, err := c.FormValues()
	if err != nil {
		return s.redirectWithFlash(c, "/login", "error", "Could not read the sign-in form.")
	}

	email := form.Get("email")
	password := form.Get("password")
	user, err := s.services.Auth.Authenticate(c.Request().Context(), email, password)
	if err != nil {
		return s.redirectLoginFailure(c, email, "Email or password is wrong.")
	}

	session, err := s.session(c)
	if err == nil {
		session.Values["user_id"] = user.ID.String()
		if token, err := newCSRFToken(); err == nil {
			session.Values[csrfTokenSessionKey] = token
		} else {
			delete(session.Values, csrfTokenSessionKey)
		}
		_ = session.Save(c.Request(), c.Response())
	}

	if user.MustChangePassword {
		return c.Redirect(http.StatusSeeOther, "/change-password")
	}

	return c.Redirect(http.StatusSeeOther, "/dashboard")
}

func (s *Server) logoutPost(c *echo.Context) error {
	session, err := s.session(c)
	if err == nil {
		session.Options.MaxAge = -1
		_ = session.Save(c.Request(), c.Response())
	}
	return c.Redirect(http.StatusSeeOther, "/login")
}

func (s *Server) changePasswordPage(c *echo.Context) error {
	return s.render(c, "change_password", ChangePasswordPageData{
		BaseData: s.baseData(c, "Change Password", ""),
	})
}

func (s *Server) changePasswordPost(c *echo.Context) error {
	user := s.currentUser(c)
	if user == nil {
		return c.Redirect(http.StatusSeeOther, "/login")
	}

	form, err := c.FormValues()
	if err != nil {
		return s.redirectWithFlash(c, "/change-password", "error", "Could not read the password form.")
	}

	currentPassword := form.Get("current_password")
	password := form.Get("password")
	confirm := form.Get("confirm_password")
	if password != confirm {
		return s.redirectWithFlash(c, "/change-password", "error", "The two passwords do not match.")
	}
	if err := s.services.Auth.ChangePassword(c.Request().Context(), user.ID.String(), currentPassword, password); err != nil {
		return s.redirectWithFlash(c, "/change-password", "error", flashServiceError(err, "Could not update the password."))
	}
	return s.redirectWithFlash(c, "/dashboard", "success", "Password updated.")
}

func extractFirstFlash(flashes []Flash, kind string) (string, []Flash) {
	for i, flash := range flashes {
		if flash.Kind == kind {
			remaining := make([]Flash, 0, len(flashes)-1)
			remaining = append(remaining, flashes[:i]...)
			remaining = append(remaining, flashes[i+1:]...)
			return flash.Message, remaining
		}
	}
	return "", flashes
}

func (s *Server) redirectLoginFailure(c *echo.Context, email, message string) error {
	session, err := s.session(c)
	if err == nil {
		email = strings.TrimSpace(email)
		if email == "" {
			delete(session.Values, loginEmailSessionKey)
		} else {
			session.Values[loginEmailSessionKey] = email
		}
		session.AddFlash("error|" + message)
		_ = session.Save(c.Request(), c.Response())
	}
	return c.Redirect(http.StatusSeeOther, "/login")
}

func popSessionStringsFromSession(session *sessions.Session, keys ...string) (map[string]string, bool) {
	values := make(map[string]string, len(keys))
	changed := false
	for _, key := range keys {
		raw, ok := session.Values[key]
		if !ok {
			values[key] = ""
			continue
		}

		delete(session.Values, key)
		changed = true

		value, ok := raw.(string)
		if !ok {
			values[key] = ""
			continue
		}
		values[key] = strings.TrimSpace(value)
	}

	return values, changed
}
