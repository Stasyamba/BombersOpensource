package profile

import (
	"context"
	"fmt"
	"time"
)

// AcknowledgeControlsIntro is monotonic UI metadata, independent of economic
// version and loadout. PostgreSQL serializes the one-row update with Ready;
// retry after an unknown COMMIT returns the original server timestamp.
func (r *Reader) AcknowledgeControlsIntro(ctx context.Context, profileID string, at time.Time) (time.Time, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer lease.Release()
	var saved time.Time
	err = lease.QueryRow(ctx, `UPDATE profiles SET controls_intro_ack=COALESCE(controls_intro_ack,$2) WHERE id=$1 RETURNING controls_intro_ack`, profileID, at.UTC()).Scan(&saved)
	if err != nil {
		return time.Time{}, fmt.Errorf("acknowledge controls intro: %w", err)
	}
	return saved, nil
}
