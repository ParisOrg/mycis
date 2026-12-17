package httpui

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"mycis/internal/db"
)

func TestRouterCompressesHTMLResponses(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()

	s.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", got)
	}

	reader, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("open gzip body: %v", err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	if !strings.Contains(string(body), "mycis-sans-v1.woff2") {
		t.Fatal("expected decompressed HTML to reference subset font")
	}
}

func TestRouterSkipsGzipAndCachesVersionedFont(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/assets/fonts/mycis-sans-v1.woff2", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()

	s.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected woff2 not to be gzipped, got %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected Cache-Control: got %q", got)
	}
}

func TestAssetCacheHeadersMarksVersionedAssetImmutable(t *testing.T) {
	t.Parallel()

	e := newStaticAssetTestRouter(t)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.css?v=abc123", nil))
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable Cache-Control, got %q", got)
	}
}

func TestAssetCacheHeadersUsesShortTTLWithoutVersion(t *testing.T) {
	t.Parallel()

	e := newStaticAssetTestRouter(t)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.css", nil))
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Fatalf("expected short Cache-Control, got %q", got)
	}
}

func TestAssetCacheHeadersOmitsCacheControlOnNotFound(t *testing.T) {
	t.Parallel()

	e := newStaticAssetTestRouter(t)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing.css?v=abc123", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "" {
		t.Fatalf("expected empty Cache-Control on 404, got %q", got)
	}
}

func TestRouterHealthzReturnsOK(t *testing.T) {
	s := newTestServer(t)

	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
}

func TestRouterReadyzReturns503WhenCheckFails(t *testing.T) {
	s := newTestServer(t)
	s.SetReadinessCheck(func(context.Context) error { return errors.New("db down") })

	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when readiness check fails, got %d", rec.Code)
	}
}

func TestRouterReadyzReturns503AfterMarkNotReady(t *testing.T) {
	s := newTestServer(t)
	s.MarkNotReady()

	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after MarkNotReady, got %d", rec.Code)
	}
}

func TestFormatDateInputReturnsEmptyForZeroTime(t *testing.T) {
	t.Parallel()

	if got := formatDateInput(time.Time{}); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	if got := formatDateInput(time.Date(2026, time.May, 4, 0, 0, 0, 0, time.UTC)); got != "2026-05-04" {
		t.Fatalf("unexpected formatted date: %q", got)
	}
}

func TestEnumDisplayLabels(t *testing.T) {
	t.Parallel()

	if got := statusLabel(db.AssessmentItemStatusReadyForReview); got != "Ready For Review" {
		t.Fatalf("unexpected statusLabel: %q", got)
	}
	if got := assessmentStatus(db.AssessmentStatusActive); got != "Active" {
		t.Fatalf("unexpected assessmentStatus: %q", got)
	}
	if got := itemPriority(db.ItemPriorityCritical); got != "Critical" {
		t.Fatalf("unexpected itemPriority: %q", got)
	}
}

func newStaticAssetTestRouter(t *testing.T) *echo.Echo {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.css"), []byte("body{color:#000}"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Static("/assets", dir, assetCacheHeaders)
	return e
}
