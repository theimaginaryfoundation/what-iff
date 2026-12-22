package datastore

import (
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/signup"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"go.uber.org/zap"
)

// Datastore handles database operations
type Datastore struct {
	dbClient    *ent.Client
	sqlDB       *sql.DB
	logger      *zap.Logger
	metrics     *telemetry.Metrics
	tokenCrypto *tokenCrypto
	// dialectName caches the SQL dialect of dbClient (sqlDialect in accountdeletion.go).
	dialectName atomic.Value
	// sharePruneEvery spaces out RecordShareUnlockAttempt's deletes of old tries and bans, and
	// lastSharePrune is when (by the try's time, Unix nanoseconds) they last ran.
	sharePruneEvery time.Duration
	lastSharePrune  atomic.Int64
	// signupPolicy limits which email domains may get a new account (SetSignupPolicy).
	signupPolicy signup.Policy
	// lastAgentJobRunPrune is when old agent-job runs were last deleted (pruneAgentJobRuns).
	lastAgentJobRunPrune atomic.Int64
	// provisionHooks run after a new account is committed (OnUserProvisioned).
	provisionMu    sync.RWMutex
	provisionHooks []UserProvisionedHook
}

// NewDatastore creates a new Datastore.
// sqlDB is the underlying *sql.DB used for raw queries that don't need transactions.
// metrics may be nil (e.g. in tests); optional counters are skipped when unset.
func NewDatastore(dbClient *ent.Client, sqlDB *sql.DB, logger *zap.Logger, tokenEncryptionSecret string, metrics *telemetry.Metrics) (*Datastore, error) {
	ds := &Datastore{
		dbClient: dbClient,
		sqlDB:    sqlDB,
		logger:   logger,
		metrics:  metrics,
		// Old tries and bans only cost room; a minute between deletes keeps a burst of tries from
		// running a table-wide delete each.
		sharePruneEvery: time.Minute,
	}

	crypto, err := newTokenCrypto(tokenEncryptionSecret)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize token crypto: %w", err)
	}
	ds.tokenCrypto = crypto

	return ds, nil
}
