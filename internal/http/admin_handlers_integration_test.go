package httpui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/gorilla/sessions"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"

	"mycis/internal/auth"
	"mycis/internal/config"
	"mycis/internal/db"
	"mycis/internal/service"
)

type httpTestTemplateDB struct {
	mu           sync.Mutex
	adminPool    *pgxpool.Pool
	templateName string
	seq          atomic.Uint64
}

var httpTemplateDB httpTestTemplateDB

func TestMain(m *testing.M) {
	restore := auth.UseFastParamsForTest()
	code := m.Run()
	restore()
	httpTemplateDB.cleanup()
	os.Exit(code)
}

type httpIntegrationHarness struct {
	ctx      context.Context
	rootDir  string
	services *service.Services
}

func TestUserUpdatePostInvalidPasswordKeepsEditDialogState(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)

	admin := h.createUser(t, "Admin User", "admin@example.com", db.UserRoleAdmin)
	user := h.createUser(t, "Original User", "original@example.com", db.UserRoleEditor)

	form := url.Values{
		"user_id":  []string{user.ID.String()},
		"name":     []string{"Updated User"},
		"email":    []string{user.Email},
		"role":     []string{string(db.UserRoleAssessmentManager)},
		"password": []string{"short"},
	}
	redirectRec := submitUserUpdate(t, s, admin, form)
	if redirectRec.Code != http.StatusSeeOther {
		t.Fatalf("unexpected redirect status: got %d want %d", redirectRec.Code, http.StatusSeeOther)
	}
	if location := redirectRec.Header().Get(echo.HeaderLocation); location != "/admin/users" {
		t.Fatalf("unexpected redirect location: got %q want %q", location, "/admin/users")
	}

	body := renderUsersPage(t, s, admin, findSessionCookie(t, redirectRec.Result().Cookies()))
	for _, want := range []string{
		`id="edit-user-dialog" data-dialog-auto-open="true"`,
		`value="Updated User"`,
		`value="original@example.com"`,
		`password must be at least 10 characters`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected response body to contain %q", want)
		}
	}
}

func TestUserUpdatePostPasswordResetShowsFlashAndUpdatesPassword(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)

	admin := h.createUser(t, "Admin User", "admin@example.com", db.UserRoleAdmin)
	user := h.createUser(t, "Original User", "original@example.com", db.UserRoleEditor)

	form := url.Values{
		"user_id":  []string{user.ID.String()},
		"name":     []string{"Updated User"},
		"email":    []string{user.Email},
		"role":     []string{string(db.UserRoleAssessmentManager)},
		"password": []string{"new-password-12345"},
	}
	redirectRec := submitUserUpdate(t, s, admin, form)
	if redirectRec.Code != http.StatusSeeOther {
		t.Fatalf("unexpected redirect status: got %d want %d", redirectRec.Code, http.StatusSeeOther)
	}
	if location := redirectRec.Header().Get(echo.HeaderLocation); location != "/admin/users" {
		t.Fatalf("unexpected redirect location: got %q want %q", location, "/admin/users")
	}

	body := renderUsersPage(t, s, admin, findSessionCookie(t, redirectRec.Result().Cookies()))
	if !strings.Contains(body, `Updated original@example.com and reset the password.`) {
		t.Fatal("expected success flash describing the password reset")
	}

	reloaded, err := h.services.Auth.GetUserByID(h.ctx, user.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Name != "Updated User" {
		t.Fatalf("unexpected updated name: got %q want %q", reloaded.Name, "Updated User")
	}
	if reloaded.Role != db.UserRoleAssessmentManager {
		t.Fatalf("unexpected updated role: got %q want %q", reloaded.Role, db.UserRoleAssessmentManager)
	}
	if !reloaded.MustChangePassword {
		t.Fatal("expected password reset to require a password change")
	}

	authenticated, err := h.services.Auth.Authenticate(h.ctx, user.Email, "new-password-12345")
	if err != nil {
		t.Fatal(err)
	}
	if authenticated.ID != user.ID {
		t.Fatalf("unexpected authenticated user: got %s want %s", authenticated.ID, user.ID)
	}
}

func TestRouterSessionCookieIsEncrypted(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	user := h.createUser(t, "User", "enc@example.com", db.UserRoleEditor)
	authCookie := loginViaRouter(t, router, user.Email, "password-12345")

	// Signing-only store (no encryption key) must fail to decode an encrypted cookie.
	authKey, _ := deriveSessionKeys(s.cfg.SessionKey)
	signingOnly := sessions.NewCookieStore(authKey)
	signingReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	signingReq.AddCookie(authCookie)
	if _, err := signingOnly.Get(signingReq, sessionName); err == nil {
		t.Fatal("expected signing-only codec without encryption key to reject encrypted session cookie")
	}

	// Fresh request so Gorilla's per-request session registry does not reuse the signing-only failure.
	verifyReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	verifyReq.AddCookie(authCookie)
	session, err := s.store.Get(verifyReq, sessionName)
	if err != nil {
		t.Fatalf("expected server store to decode encrypted cookie, got %v", err)
	}
	if session.Values["user_id"] != user.ID.String() {
		t.Fatalf("unexpected decoded user_id: %v", session.Values["user_id"])
	}
}

func TestRouterLoginRotatesCSRFToken(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	user := h.createUser(t, "User", "csrfrotate@example.com", db.UserRoleEditor)

	loginGetRec := httptest.NewRecorder()
	router.ServeHTTP(loginGetRec, httptest.NewRequest(http.MethodGet, "/login", nil))
	preLoginCookie := findSessionCookie(t, loginGetRec.Result().Cookies())
	preLoginCSRF := extractCSRFToken(t, loginGetRec.Body.String())

	form := url.Values{
		"email":      {user.Email},
		"password":   {"password-12345"},
		"csrf_token": {preLoginCSRF},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	postReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	postReq.AddCookie(preLoginCookie)
	postRec := httptest.NewRecorder()
	router.ServeHTTP(postRec, postReq)
	authCookie := findSessionCookie(t, postRec.Result().Cookies())

	cpReq := httptest.NewRequest(http.MethodGet, "/change-password", nil)
	cpReq.AddCookie(authCookie)
	cpRec := httptest.NewRecorder()
	router.ServeHTTP(cpRec, cpReq)
	if extractCSRFToken(t, cpRec.Body.String()) == preLoginCSRF {
		t.Fatal("expected CSRF token to rotate on login")
	}

	staleForm := url.Values{"csrf_token": {preLoginCSRF}}
	staleReq := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(staleForm.Encode()))
	staleReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	staleReq.AddCookie(authCookie)
	staleRec := httptest.NewRecorder()
	router.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusForbidden {
		t.Fatalf("expected pre-login CSRF token to be rejected after login, got %d", staleRec.Code)
	}
}

func TestRouterEnforcesPasswordChangeAndRequiresCurrentPassword(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	user, err := h.services.Auth.CreateUserWithPassword(h.ctx, "MustChange", "mustchange@example.com", "password-12345", db.UserRoleEditor, true)
	if err != nil {
		t.Fatal(err)
	}
	authCookie := loginViaRouter(t, router, user.Email, "password-12345")

	// Protected routes redirect to /change-password.
	dashReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	dashReq.AddCookie(authCookie)
	dashRec := httptest.NewRecorder()
	router.ServeHTTP(dashRec, dashReq)
	if dashRec.Code != http.StatusSeeOther || dashRec.Header().Get(echo.HeaderLocation) != "/change-password" {
		t.Fatalf("expected /dashboard to redirect to /change-password, got %d %q", dashRec.Code, dashRec.Header().Get(echo.HeaderLocation))
	}

	// Wrong current password is rejected.
	cpGetReq := httptest.NewRequest(http.MethodGet, "/change-password", nil)
	cpGetReq.AddCookie(authCookie)
	cpGetRec := httptest.NewRecorder()
	router.ServeHTTP(cpGetRec, cpGetReq)
	csrf := extractCSRFToken(t, cpGetRec.Body.String())

	wrongForm := url.Values{
		"csrf_token":       {csrf},
		"current_password": {"wrong-password"},
		"password":         {"new-password-12345"},
		"confirm_password": {"new-password-12345"},
	}
	wrongReq := httptest.NewRequest(http.MethodPost, "/change-password", strings.NewReader(wrongForm.Encode()))
	wrongReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	wrongReq.AddCookie(authCookie)
	wrongRec := httptest.NewRecorder()
	router.ServeHTTP(wrongRec, wrongReq)
	if wrongRec.Header().Get(echo.HeaderLocation) != "/change-password" {
		t.Fatalf("expected redirect back to /change-password on wrong current password, got %q", wrongRec.Header().Get(echo.HeaderLocation))
	}

	// Correct current password succeeds and unlocks /dashboard.
	okForm := url.Values{
		"csrf_token":       {csrf},
		"current_password": {"password-12345"},
		"password":         {"new-password-12345"},
		"confirm_password": {"new-password-12345"},
	}
	okReq := httptest.NewRequest(http.MethodPost, "/change-password", strings.NewReader(okForm.Encode()))
	okReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	okReq.AddCookie(authCookie)
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Header().Get(echo.HeaderLocation) != "/dashboard" {
		t.Fatalf("expected redirect to /dashboard after password change, got %q", okRec.Header().Get(echo.HeaderLocation))
	}
}

func TestRouterAdminUsersRejectsNonAdmin(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	editor := h.createUser(t, "Editor User", "editor@example.com", db.UserRoleEditor)
	editorCookie := loginViaRouter(t, router, editor.Email, "password-12345")

	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req.AddCookie(editorCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get(echo.HeaderLocation) != "/dashboard" {
		t.Fatalf("expected non-admin /admin/users to redirect to /dashboard, got %d %q", rec.Code, rec.Header().Get(echo.HeaderLocation))
	}
}

func TestRouterAdminUsersRendersUTF8AvatarAndSavesSessionOnce(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	admin := h.createUser(t, "Łukasz Admin", "admin@example.com", db.UserRoleAdmin)
	adminCookie := loginViaRouter(t, router, admin.Email, "password-12345")

	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /admin/users, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), ">Ł<") {
		t.Fatal("expected rune-safe avatar initial Ł in sidebar")
	}
	if got := len(rec.Header().Values("Set-Cookie")); got > 1 {
		t.Fatalf("expected at most one Set-Cookie header, got %d", got)
	}
}

func TestRouterAssessmentDetailHidesBulkPromptForEditors(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	_, assessment, _ := h.seedSyntheticAssessment(t, "http-bulk-hide", "Summary text", "")
	editor := h.createUser(t, "Editor", "editor@example.com", db.UserRoleEditor)
	editorCookie := loginViaRouter(t, router, editor.Email, "password-12345")

	req := httptest.NewRequest(http.MethodGet, "/assessments/"+assessment.ID.String(), nil)
	req.AddCookie(editorCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on assessment detail, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "assessment-bulk-inline") {
		t.Fatal("did not expect bulk prompt for non-manager editor")
	}
}

func TestRouterItemDetailFallsBackToSummaryWhenDescriptionEmpty(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	admin, _, items := h.seedSyntheticAssessment(t, "http-summary-fallback", "Synthetic fallback summary", "")
	adminCookie := loginViaRouter(t, router, admin.Email, "password-12345")

	req := httptest.NewRequest(http.MethodGet, "/items/"+items[0].ID.String(), nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on item detail, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Synthetic fallback summary") {
		t.Fatal("expected item detail to render ItemSummary when ItemDescription is empty")
	}
}

func TestRouterItemDetailRetainsDemotedViewerInOwnerDropdown(t *testing.T) {
	h := newHTTPIntegrationHarness(t)
	s := h.newServer(t)
	router := s.Router()

	admin, _, items := h.seedSyntheticAssessment(t, "http-demoted-viewer", "Summary", "Description")
	assignee := h.createUser(t, "Demoted Owner", "demoted@example.com", db.UserRoleEditor)

	if err := h.services.Items.Update(h.ctx, admin, service.UpdateItemInput{
		ID: items[0].ID, OwnerUserID: &assignee.ID, Status: db.AssessmentItemStatusInProgress,
		Priority: items[0].Priority, DueDate: items[0].DueDate,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.services.Auth.UpdateUser(h.ctx, service.UpdateUserInput{
		ActorID: admin.ID, ID: assignee.ID.String(), Name: assignee.Name, Role: db.UserRoleViewer,
	}); err != nil {
		t.Fatal(err)
	}

	adminCookie := loginViaRouter(t, router, admin.Email, "password-12345")
	req := httptest.NewRequest(http.MethodGet, "/items/"+items[0].ID.String(), nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on item detail, got %d", rec.Code)
	}
	wantOption := fmt.Sprintf(`<option value="%s" selected>Demoted Owner</option>`, assignee.ID)
	if !strings.Contains(rec.Body.String(), wantOption) {
		t.Fatalf("expected demoted viewer to remain selected in owner dropdown")
	}
}

func (h *httpIntegrationHarness) seedSyntheticAssessment(t *testing.T, prefix, summary, description string) (db.User, db.Assessment, []db.ListAssessmentItemsRow) {
	t.Helper()

	slug := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	seedPath := filepath.Join(h.rootDir, "seed", "frameworks", slug+".yaml")
	contents := fmt.Sprintf(`framework:
  slug: %s
  label: Test Framework
  version: 1.0.0
groups:
  - code: "1"
    title: Group 1
    summary: Group summary
items:
  - group_code: "1"
    code: "1.1"
    title: Control 1.1
    summary: %q
    description: %q
    asset_class: Devices
    security_function: Identify
    tags: ["ig1"]
`, slug, summary, description)
	if err := os.WriteFile(seedPath, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(seedPath) })

	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}
	admin := h.createUser(t, "Admin", "admin@example.com", db.UserRoleAdmin)
	frameworks, err := h.services.Frameworks.ListFrameworks(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, service.CreateAssessmentInput{
		FrameworkID: frameworks[0].ID,
		Name:        "Test Cycle",
		Scope:       "Prod",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), service.AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	return admin, assessment, items
}

func loginViaRouter(t *testing.T, router http.Handler, email, password string) *http.Cookie {
	t.Helper()

	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/login", nil))
	cookie := findSessionCookie(t, getRec.Result().Cookies())
	csrf := extractCSRFToken(t, getRec.Body.String())

	form := url.Values{
		"email":      {email},
		"password":   {password},
		"csrf_token": {csrf},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	postReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	postReq.AddCookie(cookie)
	postRec := httptest.NewRecorder()
	router.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusSeeOther {
		t.Fatalf("login failed with status %d", postRec.Code)
	}
	return findSessionCookie(t, postRec.Result().Cookies())
}

func newHTTPIntegrationHarness(t *testing.T) *httpIntegrationHarness {
	t.Helper()

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := context.Background()
	rootDir := httpRepoRoot(t)
	withHTTPWorkingDirectory(t, rootDir)

	testDatabaseURL := httpTemplateDB.clone(t, ctx, databaseURL, rootDir)

	pool, err := pgxpool.New(ctx, testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	return &httpIntegrationHarness{
		ctx:      ctx,
		rootDir:  rootDir,
		services: service.New(pool),
	}
}

func (h *httpIntegrationHarness) newServer(t *testing.T) *Server {
	t.Helper()

	server, err := NewServer(config.Config{
		AppName:    "Controls Tracker",
		SessionKey: "0123456789abcdef0123456789abcdef",
	}, h.services)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func (h *httpIntegrationHarness) createUser(t *testing.T, name, email string, role db.UserRole) db.User {
	t.Helper()

	user, err := h.services.Auth.CreateUserWithPassword(h.ctx, name, email, "password-12345", role, false)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func submitUserUpdate(t *testing.T, s *Server, currentUser db.User, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	e := echo.New()
	body := strings.NewReader(form.Encode())
	req := httptest.NewRequest(http.MethodPost, "/admin/users/edit", body)
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set(userKey, &currentUser)

	if err := s.userUpdatePost(c); err != nil {
		t.Fatal(err)
	}

	return rec
}

func renderUsersPage(t *testing.T, s *Server, currentUser db.User, sessionCookie *http.Cookie) string {
	t.Helper()

	e := echo.New()
	e.Renderer = templateRenderer{templates: s.templates}

	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set(userKey, &currentUser)

	if err := s.usersPage(c); err != nil {
		t.Fatal(err)
	}

	return rec.Body.String()
}

func httpRepoRoot(t *testing.T) string {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not determine caller path")
	}

	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
}

func withHTTPWorkingDirectory(t *testing.T, dir string) {
	t.Helper()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})
}

func (d *httpTestTemplateDB) clone(t *testing.T, ctx context.Context, baseDatabaseURL, rootDir string) string {
	t.Helper()

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.adminPool == nil {
		adminPool, err := pgxpool.New(ctx, baseDatabaseURL)
		if err != nil {
			t.Fatal(err)
		}

		templateName := fmt.Sprintf("mycis_http_tmpl_%d_%d", os.Getpid(), time.Now().UnixNano())
		if _, err := adminPool.Exec(ctx, `CREATE DATABASE "`+templateName+`"`); err != nil {
			adminPool.Close()
			t.Fatal(err)
		}

		templateURL := httpDatabaseURLWithName(t, baseDatabaseURL, templateName)
		if err := runHTTPMigrationsAtURL(templateURL, rootDir); err != nil {
			_, _ = adminPool.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+templateName+`" WITH (FORCE)`)
			adminPool.Close()
			t.Fatal(err)
		}
		_, _ = adminPool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, templateName)

		d.adminPool = adminPool
		d.templateName = templateName
	}

	databaseName := fmt.Sprintf("mycis_http_%d_%d", os.Getpid(), d.seq.Add(1))
	if _, err := d.adminPool.Exec(ctx, `CREATE DATABASE "`+databaseName+`" TEMPLATE "`+d.templateName+`"`); err != nil {
		t.Fatal(err)
	}

	adminPool := d.adminPool
	t.Cleanup(func() {
		if _, err := adminPool.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+databaseName+`" WITH (FORCE)`); err != nil {
			t.Errorf("drop http test database: %v", err)
		}
	})

	return httpDatabaseURLWithName(t, baseDatabaseURL, databaseName)
}

func (d *httpTestTemplateDB) cleanup() {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.adminPool == nil {
		return
	}
	if d.templateName != "" {
		_, _ = d.adminPool.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+d.templateName+`" WITH (FORCE)`)
	}
	d.adminPool.Close()
	d.adminPool = nil
	d.templateName = ""
}

func httpDatabaseURLWithName(t *testing.T, baseDatabaseURL, databaseName string) string {
	t.Helper()

	parsedURL, err := url.Parse(baseDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	parsedURL.Path = "/" + databaseName
	return parsedURL.String()
}

func runHTTPMigrationsAtURL(databaseURL, rootDir string) error {
	sourceURL := "file://" + filepath.Join(rootDir, "db", "migrations")
	m, err := migrate.New(sourceURL, databaseURL)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = m.Close()
	}()

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return err
	}
	return nil
}
