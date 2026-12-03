package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/repository"
)

func TestAIAccountSlotIsSharedAndReleasedAfterCancellation(t *testing.T) {
	pool := testDatabase(t)
	first, second := repository.NewPostgres(pool), repository.NewPostgres(pool)
	ctx, cancel := context.WithCancel(t.Context())
	release, ok := first.TryAcquireAI(ctx, "account-A")
	if !ok {
		cancel()
		t.Fatal("first account admission failed")
	}
	defer release()
	started := time.Now()
	if other, ok := second.TryAcquireAI(t.Context(), "account-A"); ok {
		other()
		t.Fatal("same account admitted twice")
	}
	if time.Since(started) > time.Second {
		t.Fatal("busy account waited for the slot")
	}
	other, ok := second.TryAcquireAI(t.Context(), "account-B")
	if !ok {
		t.Fatal("independent account blocked")
	}
	other()
	cancel()
	release()
	release()
	again, ok := second.TryAcquireAI(t.Context(), "account-A")
	if !ok {
		t.Fatal("cancelled generation retained the account lock")
	}
	again()
}
