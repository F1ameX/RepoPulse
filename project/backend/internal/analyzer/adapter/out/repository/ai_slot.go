package repository

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"
)

// TryAcquireAI uses a transaction-scoped, non-waiting PostgreSQL advisory lock.
// All replicas using one account must configure the same non-secret account ID.
// The raw account ID and credentials are never sent to SQL or written to logs.
func (p *Postgres) TryAcquireAI(ctx context.Context, account string) (func(), bool) {
	admission, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	tx, err := p.pool.Begin(admission)
	if err != nil {
		return nil, false
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
			defer done()
			_ = tx.Rollback(cleanup)
		})
	}
	hash := sha256.Sum256([]byte("repopulse:gigachat:" + account))
	var acquired bool
	if err := tx.QueryRow(admission, "SELECT pg_try_advisory_xact_lock($1)", int64(binary.BigEndian.Uint64(hash[:8]))).Scan(&acquired); err != nil || !acquired {
		release()
		return nil, false
	}
	return release, true
}
