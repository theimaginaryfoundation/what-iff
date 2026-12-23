package database

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// BackfillMemoryConfidence gives memories stored with a confidence of exactly 0 the default. The
// create_memory tool used to leave confidence unset, so every memory an agent saved was stored as
// 0, and a merge into one of them kept the 0.
//
// It needs no marker to tell those from a 0 somebody chose, because nobody can choose one: every
// request takes low, medium or high, and the lowest is stored as 0.3. Running on every start also
// repairs a row an older instance writes while a deployment is rolling out. If an exact 0 ever
// becomes settable, retire this first.
//
// Some of those memories are at 0.3 instead: starring, moving or editing one used to round its 0 up
// to the low bucket. They look the same as memories saved as low on purpose, so they are left as
// they are.
//
// updated_at is left alone, so the repair does not reorder anyone's memories. It returns the number
// of rows it changed.
func BackfillMemoryConfidence(ctx context.Context, client *ent.Client, logger *zap.Logger) (int, error) {
	res, err := client.ExecContext(ctx,
		"UPDATE "+memory.Table+" SET "+memory.FieldConfidence+" = $1 WHERE "+memory.FieldConfidence+" = 0",
		models.DefaultMemoryConfidence)
	if err != nil {
		return 0, fmt.Errorf("set the default confidence on memories stored without one: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count the memories given a default confidence: %w", err)
	}
	if n > 0 && logger != nil {
		logger.Info("gave memories saved without a confidence the default", zap.Int64("memories", n))
	}
	return int(n), nil
}
