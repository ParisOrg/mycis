package httpui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"mycis/internal/config"
	"mycis/internal/db"
	"mycis/internal/service"
)

const sessionName = "mycis_session"

type Server struct {
	cfg          config.Config
	services     *service.Services
	store        *sessions.CookieStore
	templates    map[string]*template.Template
	assetVersion string
	ready        atomic.Bool
	readyCheck   func(context.Context) error
}

type pageConfig struct {
	Layout string
	File   string
}

type templateRenderer struct {
	templates map[string]*template.Template
}

func (r templateRenderer) Render(c *echo.Context, w io.Writer, page string, data any) error {
	tmpl, ok := r.templates[page]
	if !ok {
		return echo.NewHTTPError(http.StatusInternalServerError, "template missing")
	}
	return tmpl.ExecuteTemplate(w, "layout", data)
}

func deriveSessionKeys(secret string) ([]byte, []byte) {
	authKey := sha256.Sum256([]byte("mycis-session-auth:" + secret))
	encKey := sha256.Sum256([]byte("mycis-session-enc:" + secret))
	return authKey[:], encKey[:]
}

func NewServer(cfg config.Config, services *service.Services) (*Server, error) {
	authKey, encKey := deriveSessionKeys(cfg.SessionKey)
	store := sessions.NewCookieStore(authKey, encKey)
	store.Options = &sessions.Options{
		Path:     "/",
		HttpOnly: true,
		Secure:   cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   60 * 60 * 12,
	}
	store.MaxAge(60 * 60 * 12)

	assetVersion := computeAssetVersion(
		filepath.Join("public", "assets", "app.css"),
		filepath.Join("public", "assets", "app.js"),
	)

	templates, err := buildTemplateCache(assetVersion)
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg:          cfg,
		services:     services,
		store:        store,
		templates:    templates,
		assetVersion: assetVersion,
	}
	s.ready.Store(true)
	return s, nil
}

func (s *Server) SetReadinessCheck(check func(context.Context) error) {
	s.readyCheck = check
}

func (s *Server) MarkNotReady() {
	s.ready.Store(false)
}

func computeAssetVersion(paths ...string) string {
	hasher := sha256.New()
	hashedAny := false
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		hasher.Write([]byte(path))
		hasher.Write([]byte{0})
		hasher.Write(data)
		hasher.Write([]byte{0})
		hashedAny = true
	}
	if !hashedAny {
		return ""
	}
	return "?v=" + hex.EncodeToString(hasher.Sum(nil))[:12]
}

func (s *Server) Router() http.Handler {
	e := echo.New()
	e.Renderer = templateRenderer{templates: s.templates}

	e.Use(middleware.RequestID())
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())
	e.Use(middleware.GzipWithConfig(middleware.GzipConfig{
		Level:     5,
		MinLength: 1024,
		Skipper: func(c *echo.Context) bool {
			path := c.Request().URL.Path
			return strings.HasSuffix(path, ".woff2") || path == "/healthz" || path == "/readyz"
		},
	}))

	e.GET("/healthz", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})
	e.GET("/readyz", s.readyz)

	e.Static("/assets", "public/assets", assetCacheHeaders)

	app := e.Group("")
	app.Use(s.withCurrentUser)
	app.GET("/", s.handleRoot)
	app.GET("/login", s.loginPage)
	app.POST("/login", s.loginPost, s.protectCSRF)

	auth := app.Group("")
	auth.Use(s.requireAuth)
	auth.Use(s.protectCSRF)
	auth.POST("/logout", s.logoutPost)
	auth.GET("/change-password", s.changePasswordPage)
	auth.POST("/change-password", s.changePasswordPost)

	protected := auth.Group("")
	protected.Use(s.enforcePasswordChange)
	protected.GET("/dashboard", s.dashboardPage)
	protected.GET("/frameworks", s.frameworksPage)
	protected.GET("/assessments", s.assessmentsPage)
	protected.GET("/assessments/new", s.assessmentNewPage)
	protected.POST("/assessments/new", s.assessmentCreatePost)
	protected.GET("/assessments/:assessmentID", s.assessmentDetailPage)
	protected.POST("/assessments/:assessmentID/bulk", s.assessmentBulkPost)
	protected.GET("/assessments/:assessmentID/cycle", s.assessmentCyclePage)
	protected.POST("/assessments/:assessmentID/cycle", s.assessmentCyclePost)
	protected.GET("/items/:itemID", s.itemDetailPage)
	protected.POST("/items/:itemID", s.itemUpdatePost)
	protected.POST("/items/:itemID/comments", s.itemCommentPost)
	protected.POST("/items/:itemID/evidence", s.itemEvidencePost)
	protected.GET("/admin/users", s.usersPage)
	protected.POST("/admin/users", s.userCreatePost)
	protected.POST("/admin/users/edit", s.userUpdatePost)

	return e
}

func (s *Server) readyz(c *echo.Context) error {
	if !s.ready.Load() {
		return c.String(http.StatusServiceUnavailable, "shutting down")
	}
	if s.readyCheck != nil {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := s.readyCheck(ctx); err != nil {
			return c.String(http.StatusServiceUnavailable, "unavailable")
		}
	}
	return c.String(http.StatusOK, "ready")
}

func assetCacheHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if resp, err := echo.UnwrapResponse(c.Response()); err == nil {
			req := c.Request()
			cacheControl := "public, max-age=300"
			if req.URL.Query().Get("v") != "" || strings.HasPrefix(req.URL.Path, "/assets/fonts/") {
				cacheControl = "public, max-age=31536000, immutable"
			}
			resp.Before(func() {
				if resp.Status >= http.StatusOK && resp.Status < http.StatusMultipleChoices || resp.Status == http.StatusNotModified {
					resp.Header().Set("Cache-Control", cacheControl)
				}
			})
		}
		return next(c)
	}
}

func buildTemplateCache(assetVersion string) (map[string]*template.Template, error) {
	pages := map[string]pageConfig{
		"login":            {Layout: "auth", File: "login.gohtml"},
		"change_password":  {Layout: "auth", File: "change_password.gohtml"},
		"dashboard":        {Layout: "app", File: "dashboard.gohtml"},
		"frameworks":       {Layout: "app", File: "frameworks.gohtml"},
		"assessments":      {Layout: "app", File: "assessments.gohtml"},
		"assessment_new":   {Layout: "app", File: "assessment_new.gohtml"},
		"assessment_show":  {Layout: "app", File: "assessment_detail.gohtml"},
		"assessment_cycle": {Layout: "app", File: "assessment_cycle.gohtml"},
		"item_show":        {Layout: "app", File: "item_detail.gohtml"},
		"users":            {Layout: "app", File: "users.gohtml"},
	}

	partialFiles, err := filepath.Glob(filepath.Join("internal", "http", "templates", "partials", "*.gohtml"))
	if err != nil {
		return nil, fmt.Errorf("glob partials: %w", err)
	}

	cache := make(map[string]*template.Template, len(pages))
	for name, cfg := range pages {
		files := append([]string{filepath.Join("internal", "http", "templates", "layouts", cfg.Layout+".gohtml")}, partialFiles...)
		files = append(files, filepath.Join("internal", "http", "templates", "pages", cfg.File))

		tmpl, err := template.New(name).Funcs(template.FuncMap{
			"assetVersion":     func() string { return assetVersion },
			"formatDate":       formatDate,
			"formatDateInput":  formatDateInput,
			"formatDateTime":   formatDateTime,
			"percentage":       percentage,
			"statusClass":      statusClass,
			"statusLabel":      statusLabel,
			"scoreValue":       scoreValue,
			"tagLabel":         tagLabel,
			"boolValue":        boolValue,
			"ptrEquals":        ptrEquals,
			"pgUUIDEquals":     pgUUIDEquals,
			"intPtrEquals":     intPtrEquals,
			"trimPointerText":  trimPointerText,
			"assessmentStatus": assessmentStatus,
			"itemPriority":     itemPriority,
			"numericFloat":     numericFloat,
			"daysOverdue":      daysOverdue,
			"avatarInitial":    avatarInitial,
		}).ParseFiles(files...)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		cache[name] = tmpl
	}

	return cache, nil
}

func (s *Server) render(c *echo.Context, page string, data any) error {
	return c.Render(http.StatusOK, page, data)
}

func formatDate(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.Format("2006-01-02")
}

func formatDateInput(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02")
}

func formatDateTime(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.Local().Format("2006-01-02 15:04")
}

func percentage(done, total int32) int {
	if total == 0 {
		return 0
	}
	return int(float64(done) / float64(total) * 100)
}

func statusClass(status any) string {
	text := strings.ReplaceAll(fmt.Sprint(status), "_", "-")
	return "status-pill status-" + text
}

func statusLabel(status any) string {
	var raw string
	switch v := status.(type) {
	case db.AssessmentItemStatus:
		raw = string(v)
	case db.AssessmentStatus:
		raw = string(v)
	case string:
		raw = v
	default:
		raw = fmt.Sprint(status)
	}

	switch raw {
	case string(db.AssessmentItemStatusNotStarted):
		return "Not Started"
	case string(db.AssessmentItemStatusInProgress):
		return "In Progress"
	case string(db.AssessmentItemStatusReadyForReview):
		return "Ready For Review"
	case string(db.AssessmentItemStatusValidated):
		return "Validated"
	case string(db.AssessmentItemStatusNotApplicable):
		return "Not Applicable"
	case string(db.AssessmentItemStatusBlocked):
		return "Blocked"
	case string(db.AssessmentStatusDraft):
		return "Draft"
	case string(db.AssessmentStatusActive):
		return "Active"
	case string(db.AssessmentStatusCompleted):
		return "Completed"
	case string(db.AssessmentStatusArchived):
		return "Archived"
	default:
		return titleizeSlug(raw)
	}
}

func scoreValue(value *int32) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%d/5", *value)
}

func trimPointerText(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func tagLabel(tag string) string {
	return strings.ToUpper(tag)
}

func boolValue(value *bool) bool {
	return value != nil && *value
}

func ptrEquals(value *string, expected string) bool {
	return value != nil && *value == expected
}

func pgUUIDEquals(value pgtype.UUID, expected uuid.UUID) bool {
	return value.Valid && value.Bytes == expected
}

func intPtrEquals(value *int32, expected int) bool {
	return value != nil && int(*value) == expected
}

func assessmentStatus(status db.AssessmentStatus) string {
	switch status {
	case db.AssessmentStatusDraft:
		return "Draft"
	case db.AssessmentStatusActive:
		return "Active"
	case db.AssessmentStatusCompleted:
		return "Completed"
	case db.AssessmentStatusArchived:
		return "Archived"
	default:
		return titleizeSlug(string(status))
	}
}

func itemPriority(priority db.ItemPriority) string {
	switch priority {
	case db.ItemPriorityLow:
		return "Low"
	case db.ItemPriorityMedium:
		return "Medium"
	case db.ItemPriorityHigh:
		return "High"
	case db.ItemPriorityCritical:
		return "Critical"
	default:
		return titleizeSlug(string(priority))
	}
}

func titleizeSlug(raw string) string {
	parts := strings.Split(raw, "_")
	for i, part := range parts {
		if part == "" {
			continue
		}
		runes := []rune(strings.ToLower(part))
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func numericFloat(n pgtype.Numeric) float64 {
	f, _ := n.Float64Value()
	return f.Float64
}

// daysOverdue returns how many whole days the given due date is past today.
// Returns 0 if the date is today or in the future. Used for inline status
// copy like "12 days late" in overdue lists.
func daysOverdue(due time.Time) int {
	if due.IsZero() {
		return 0
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	dueDay := due.UTC().Truncate(24 * time.Hour)
	if !dueDay.Before(today) {
		return 0
	}
	return int(today.Sub(dueDay).Hours() / 24)
}

func avatarInitial(name string) string {
	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 0 {
		return "?"
	}
	return strings.ToUpper(string(runes[0]))
}
