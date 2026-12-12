package repository

import (
	"context"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

// ReadUsage groups stored token totals by chat creation time in [from, to).
func (s *ConversationHistoryRepository) ReadUsage(
	ctx context.Context,
	from, to time.Time,
	interval domain.UsageInterval,
) ([]domain.UsageBucket, error) {
	createdAt := goqu.C("created_at")
	query, args, err := s.db.Dialect().From("assistant_chats").Prepared(true).
		Select("created_at", "input_tokens", "output_tokens", "total_tokens").
		Where(createdAt.Gte(from), createdAt.Lt(to), goqu.C("input_tokens").IsNotNull()).
		Order(createdAt.Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []chatRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}

	buckets := []domain.UsageBucket{}
	for _, row := range rows {
		start := interval.Start(row.CreatedAt)
		if len(buckets) == 0 {
			buckets = append(buckets, domain.UsageBucket{Start: start})
		}
		// Keep gaps between recorded buckets visible on the time axis.
		for cursor := interval.Next(buckets[len(buckets)-1].Start); !cursor.After(start); cursor = interval.Next(cursor) {
			buckets = append(buckets, domain.UsageBucket{Start: cursor})
		}
		buckets[len(buckets)-1].Add(domain.TokenUsage{
			InputTokens: row.InputTokens.Int64, OutputTokens: row.OutputTokens.Int64, TotalTokens: row.TotalTokens.Int64,
		})
	}
	return buckets, nil
}
