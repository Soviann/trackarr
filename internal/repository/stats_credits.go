package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

// TopActors returns the top N actors by distinct watched titles count.
func (r *StatsRepository) TopActors(ctx context.Context, limit int) ([]model.PersonStat, error) {
	return r.topActorsFiltered(ctx, limit, model.StatsFilter{Timeframe: "all", MediaType: "all"})
}

// TopDirectors returns the top N directors by distinct watched titles count.
func (r *StatsRepository) TopDirectors(ctx context.Context, limit int) ([]model.PersonStat, error) {
	return r.topCrewRoleFiltered(ctx, "Director", limit, model.StatsFilter{Timeframe: "all", MediaType: "all"})
}

// TopWriters returns the top N writers by distinct watched titles count.
func (r *StatsRepository) TopWriters(ctx context.Context, limit int) ([]model.PersonStat, error) {
	return r.topCrewRoleFiltered(ctx, "Writer", limit, model.StatsFilter{Timeframe: "all", MediaType: "all"})
}

// TopComposers returns the top N composers by distinct watched titles count.
func (r *StatsRepository) TopComposers(ctx context.Context, limit int) ([]model.PersonStat, error) {
	return r.topCrewRoleFiltered(ctx, "Composer", limit, model.StatsFilter{Timeframe: "all", MediaType: "all"})
}

func (r *StatsRepository) topActorsFiltered(ctx context.Context, limit int, filter model.StatsFilter) ([]model.PersonStat, error) {
	return r.topPeopleFiltered(ctx, "actor", limit, filter, "top actors")
}

func (r *StatsRepository) topCrewRoleFiltered(ctx context.Context, role string, limit int, filter model.StatsFilter) ([]model.PersonStat, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return []model.PersonStat{}, nil
	}
	return r.topPeopleFiltered(ctx, role, limit, filter, "top "+role+"s")
}

func (r *StatsRepository) topPeopleFiltered(ctx context.Context, role string, limit int, filter model.StatsFilter, label string) ([]model.PersonStat, error) {
	isTimeFiltered := filter.Timeframe == "year" || filter.Timeframe == "30d" || filter.Timeframe == "30days"
	typeCond, _ := mediaTypeCondition(filter.MediaType, "t")

	var query string
	var args []any

	if !isTimeFiltered {
		query = fmt.Sprintf(`
			SELECT
				tc.name AS name,
				COUNT(DISTINCT t.id) AS count
			FROM titles t
			JOIN title_credits tc ON tc.title_id = t.id
			WHERE tc.role = ?
			  AND (t.last_watched_at IS NOT NULL OR t.status IN ('completed', 'watching'))
			  AND %s
			GROUP BY tc.name
			ORDER BY count DESC, name ASC
			LIMIT ?
		`, typeCond)
		args = []any{role, limit}
	} else {
		timeCond, timeArgs := timeframeCondition(filter, "we")
		where := fmt.Sprintf("%s AND %s", timeCond, typeCond)
		query = fmt.Sprintf(`
			SELECT
				tc.name AS name,
				COUNT(DISTINCT t.id) AS count
			FROM watch_events we
			JOIN titles t ON we.title_id = t.id
			JOIN title_credits tc ON tc.title_id = t.id
			WHERE tc.role = ?
			  AND %s
			GROUP BY tc.name
			ORDER BY count DESC, name ASC
			LIMIT ?
		`, where)
		args = make([]any, 0, len(timeArgs)+2)
		args = append(args, role)
		args = append(args, timeArgs...)
		args = append(args, limit)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("stats: %s: %w", label, err)
	}
	defer rows.Close()

	results := []model.PersonStat{}
	for rows.Next() {
		var p model.PersonStat
		if err := rows.Scan(&p.Name, &p.Count); err != nil {
			return nil, fmt.Errorf("stats: %s scan: %w", label, err)
		}
		results = append(results, p)
	}
	return results, rows.Err()
}
