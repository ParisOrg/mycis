package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"mycis/internal/db"
)

func TestAuthServiceUpdateUserIgnoresWhitespaceOnlyPassword(t *testing.T) {
	h := newIntegrationHarness(t)

	user := h.createUser(t, "Original User", "original@example.com", db.UserRoleEditor)

	updated, err := h.services.Auth.UpdateUser(h.ctx, UpdateUserInput{
		ID:       user.ID.String(),
		Name:     "Updated User",
		Role:     db.UserRoleAssessmentManager,
		Password: "   ",
	})
	if err != nil {
		t.Fatal(err)
	}

	if updated.Name != "Updated User" {
		t.Fatalf("unexpected updated name: got %q want %q", updated.Name, "Updated User")
	}
	if updated.Role != db.UserRoleAssessmentManager {
		t.Fatalf("unexpected updated role: got %q want %q", updated.Role, db.UserRoleAssessmentManager)
	}
	if updated.MustChangePassword {
		t.Fatal("did not expect whitespace-only password to trigger a reset")
	}

	reloaded, err := h.services.Auth.GetUserByID(h.ctx, user.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.MustChangePassword {
		t.Fatal("did not expect persisted user to require a password change")
	}

	authenticated, err := h.services.Auth.Authenticate(h.ctx, user.Email, "password-12345")
	if err != nil {
		t.Fatal(err)
	}
	if authenticated.ID != user.ID {
		t.Fatalf("unexpected authenticated user: got %s want %s", authenticated.ID, user.ID)
	}
}

func TestAuthServiceAuthenticateMatchesTrimmedPassword(t *testing.T) {
	h := newIntegrationHarness(t)

	user, err := h.services.Auth.CreateUserWithPassword(h.ctx, "Padded", "padded@example.com", "  secret-12345  ", db.UserRoleEditor, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, candidate := range []string{"  secret-12345  ", "secret-12345"} {
		got, err := h.services.Auth.Authenticate(h.ctx, user.Email, candidate)
		if err != nil {
			t.Fatalf("expected authentication to succeed for %q, got %v", candidate, err)
		}
		if got.ID != user.ID {
			t.Fatalf("unexpected user: got %s want %s", got.ID, user.ID)
		}
	}
}

func TestAuthServiceDuplicateEmailReturnsConflict(t *testing.T) {
	h := newIntegrationHarness(t)

	h.createUser(t, "First", "dup@example.com", db.UserRoleEditor)

	_, err := h.services.Auth.CreateUserWithPassword(h.ctx, "Second", "DUP@example.com", "password-12345", db.UserRoleEditor, false)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
}

func TestAuthServiceChangePasswordClearsMustChange(t *testing.T) {
	h := newIntegrationHarness(t)

	user, err := h.services.Auth.CreateUserWithPassword(h.ctx, "MustChange", "change@example.com", "initial-12345", db.UserRoleEditor, true)
	if err != nil {
		t.Fatal(err)
	}

	if err := h.services.Auth.ChangePassword(h.ctx, user.ID.String(), "initial-12345", "updated-12345"); err != nil {
		t.Fatal(err)
	}

	reloaded, err := h.services.Auth.GetUserByID(h.ctx, user.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.MustChangePassword {
		t.Fatal("expected MustChangePassword to be cleared")
	}

	if _, err := h.services.Auth.Authenticate(h.ctx, user.Email, "updated-12345"); err != nil {
		t.Fatalf("expected new password to authenticate, got %v", err)
	}
}

func TestAuthServiceChangePasswordRejectsWrongCurrentPassword(t *testing.T) {
	h := newIntegrationHarness(t)

	user := h.createUser(t, "User", "wrongcurrent@example.com", db.UserRoleEditor)

	if err := h.services.Auth.ChangePassword(h.ctx, user.ID.String(), "wrong-current-pass", "updated-12345"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput for wrong current password, got %v", err)
	}
	if _, err := h.services.Auth.Authenticate(h.ctx, user.Email, "password-12345"); err != nil {
		t.Fatalf("expected original password to remain valid, got %v", err)
	}
}

func TestAuthServiceChangePasswordMissingUserReturnsNotFound(t *testing.T) {
	h := newIntegrationHarness(t)

	if err := h.services.Auth.ChangePassword(h.ctx, uuid.New().String(), "initial-12345", "updated-12345"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for unknown user, got %v", err)
	}
}

func TestAuthServiceUpdateUserRejectsSelfRoleChange(t *testing.T) {
	h := newIntegrationHarness(t)

	admin := h.createAdmin(t)

	_, err := h.services.Auth.UpdateUser(h.ctx, UpdateUserInput{
		ActorID: admin.ID,
		ID:      admin.ID.String(),
		Name:    admin.Name,
		Role:    db.UserRoleViewer,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput when admin demotes self, got %v", err)
	}

	updated, err := h.services.Auth.UpdateUser(h.ctx, UpdateUserInput{
		ActorID: admin.ID,
		ID:      admin.ID.String(),
		Name:    "Renamed Admin",
		Role:    db.UserRoleAdmin,
	})
	if err != nil {
		t.Fatalf("expected admin to keep updating own name with admin role, got %v", err)
	}
	if updated.Name != "Renamed Admin" {
		t.Fatalf("unexpected name: %q", updated.Name)
	}
}
