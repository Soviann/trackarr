package repository

import (
	"cmp"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// DuplicateGroup is a set of titles of the same media type that share an
// external ID or normalized name+year identity. SharedID is a human-readable
// representative key for the group, formatted "imdb:<value>" / "tvdb:<value>" /
// "tmdb:<value>" / "anilist:<value>" / "name:<display> (<year>)".
type DuplicateGroup struct {
	SharedID string
	Titles   []model.Title
}

// SeasonAuditRepository reads duplicate title groups and dismissal state.
type SeasonAuditRepository struct {
	db database.DBTX
}

// NewSeasonAuditRepository creates a new SeasonAuditRepository.
func NewSeasonAuditRepository(db database.DBTX) *SeasonAuditRepository {
	return &SeasonAuditRepository{db: db}
}

type auditCandidate struct {
	id        int64
	titleType model.TitleType
	year      int
	imdbID    string
	tvdbID    int64
	tmdbID    int64
	anilistID int64
	names     []auditTitleName
}

type auditTitleName struct {
	raw  string
	norm string
}

type componentExternalIDs struct {
	imdb    map[string]struct{}
	tvdb    map[int64]struct{}
	tmdb    map[int64]struct{}
	anilist map[int64]struct{}
}

func newComponentExternalIDs(c *auditCandidate) *componentExternalIDs {
	ids := &componentExternalIDs{
		imdb:    map[string]struct{}{},
		tvdb:    map[int64]struct{}{},
		tmdb:    map[int64]struct{}{},
		anilist: map[int64]struct{}{},
	}
	if c.imdbID != "" {
		ids.imdb[c.imdbID] = struct{}{}
	}
	if c.tvdbID > 0 {
		ids.tvdb[c.tvdbID] = struct{}{}
	}
	if c.tmdbID > 0 {
		ids.tmdb[c.tmdbID] = struct{}{}
	}
	if c.anilistID > 0 {
		ids.anilist[c.anilistID] = struct{}{}
	}
	return ids
}

func (c *componentExternalIDs) mergeFrom(other *componentExternalIDs) {
	for k := range other.imdb {
		c.imdb[k] = struct{}{}
	}
	for k := range other.tvdb {
		c.tvdb[k] = struct{}{}
	}
	for k := range other.tmdb {
		c.tmdb[k] = struct{}{}
	}
	for k := range other.anilist {
		c.anilist[k] = struct{}{}
	}
}

func setsConflict[T comparable](a, b map[T]struct{}) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for k := range a {
		if _, ok := b[k]; ok {
			return false
		}
	}
	return true
}

func componentsConflict(a, b *componentExternalIDs, allowDifferentAniList bool) bool {
	if setsConflict(a.imdb, b.imdb) || setsConflict(a.tvdb, b.tvdb) || setsConflict(a.tmdb, b.tmdb) {
		return true
	}
	if !allowDifferentAniList && setsConflict(a.anilist, b.anilist) {
		return true
	}
	return false
}

// DuplicateSeriesGroups returns confirmed series titles that share an external
// id (imdb, tvdb, or tmdb) with at least one other confirmed series title,
// grouped together. Each returned group has >= 2 titles.
func (r *SeasonAuditRepository) DuplicateSeriesGroups() ([]DuplicateGroup, error) {
	return r.duplicateGroups(true)
}

// DuplicateGroups returns duplicate title groups across both movies and series
// and all match statuses (confirmed, pending_review, unconfirmed), strictly
// partitioned by type. Titles are grouped by shared non-empty external IDs
// (case-insensitive imdb_id, tvdb_id, tmdb_id, anilist_id) and by normalized
// title name + non-zero year fallback, while guarding against conflicting
// external IDs and year == 0 collisions.
func (r *SeasonAuditRepository) DuplicateGroups() ([]DuplicateGroup, error) {
	return r.duplicateGroups(false)
}

func (r *SeasonAuditRepository) duplicateGroups(onlyConfirmedSeries bool) ([]DuplicateGroup, error) {
	whereClause := `WHERE type IN ('movie', 'series')`
	if onlyConfirmedSeries {
		whereClause = `WHERE type = 'series' AND match_status = 'confirmed'`
	}

	rows, err := r.db.Query(`
		SELECT id, type, year, imdb_id, tvdb_id, tmdb_id, anilist_id
		FROM titles
		` + whereClause + `
		ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("season_audit: query titles: %w", err)
	}

	var candidates []*auditCandidate
	byID := map[int64]*auditCandidate{}
	for rows.Next() {
		var id int64
		var tType string
		var year int
		var imdb sql.NullString
		var tvdb, tmdb, anilist sql.NullInt64
		if err := rows.Scan(&id, &tType, &year, &imdb, &tvdb, &tmdb, &anilist); err != nil {
			rows.Close()
			return nil, fmt.Errorf("season_audit: scan title: %w", err)
		}

		normIMDB := ""
		if imdb.Valid {
			normIMDB = strings.ToLower(strings.TrimSpace(imdb.String))
			if normIMDB == "0" {
				normIMDB = ""
			}
		}

		cand := &auditCandidate{
			id:        id,
			titleType: model.TitleType(tType),
			year:      year,
			imdbID:    normIMDB,
		}
		if tvdb.Valid && tvdb.Int64 > 0 {
			cand.tvdbID = tvdb.Int64
		}
		if tmdb.Valid && tmdb.Int64 > 0 {
			cand.tmdbID = tmdb.Int64
		}
		if anilist.Valid && anilist.Int64 > 0 {
			cand.anilistID = anilist.Int64
		}
		candidates = append(candidates, cand)
		byID[id] = cand
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("season_audit: iterate titles: %w", err)
	}
	rows.Close()

	if len(candidates) < 2 {
		return nil, nil
	}

	if !onlyConfirmedSeries {
		nameRows, err := r.db.Query(`
			SELECT tn.title_id, tn.name
			FROM title_names tn
			JOIN titles t ON t.id = tn.title_id
			WHERE t.type IN ('movie', 'series')
			ORDER BY tn.title_id ASC, tn.is_primary DESC, tn.id ASC`)
		if err != nil {
			return nil, fmt.Errorf("season_audit: query title names: %w", err)
		}
		seenNames := map[int64]map[string]struct{}{}
		for nameRows.Next() {
			var titleID int64
			var rawName string
			if err := nameRows.Scan(&titleID, &rawName); err != nil {
				nameRows.Close()
				return nil, fmt.Errorf("season_audit: scan title name: %w", err)
			}
			cand, ok := byID[titleID]
			if !ok {
				continue
			}
			norm := normalizePersonText(rawName)
			if norm == "" {
				continue
			}
			if seenNames[titleID] == nil {
				seenNames[titleID] = map[string]struct{}{}
			}
			if _, dup := seenNames[titleID][norm]; dup {
				continue
			}
			seenNames[titleID][norm] = struct{}{}
			cand.names = append(cand.names, auditTitleName{
				raw:  strings.Join(strings.Fields(rawName), " "),
				norm: norm,
			})
		}
		if err := nameRows.Err(); err != nil {
			nameRows.Close()
			return nil, fmt.Errorf("season_audit: iterate title names: %w", err)
		}
		nameRows.Close()
	}

	// Partition strictly by media type so movies and series are never grouped.
	byType := map[model.TitleType][]*auditCandidate{}
	var typeOrder []model.TitleType
	for _, cand := range candidates {
		if _, exists := byType[cand.titleType]; !exists {
			typeOrder = append(typeOrder, cand.titleType)
		}
		byType[cand.titleType] = append(byType[cand.titleType], cand)
	}

	var groups []DuplicateGroup
	for _, tType := range typeOrder {
		typeGroups, err := r.buildTypeDuplicateGroups(tType, byType[tType], onlyConfirmedSeries)
		if err != nil {
			return nil, err
		}
		groups = append(groups, typeGroups...)
	}

	slices.SortFunc(groups, func(a, b DuplicateGroup) int {
		if len(a.Titles) > 0 && len(b.Titles) > 0 {
			return cmp.Compare(a.Titles[0].ID, b.Titles[0].ID)
		}
		return cmp.Compare(a.SharedID, b.SharedID)
	})

	return groups, nil
}

func (r *SeasonAuditRepository) buildTypeDuplicateGroups(
	titleType model.TitleType,
	items []*auditCandidate,
	onlyConfirmedSeries bool,
) ([]DuplicateGroup, error) {
	if len(items) < 2 {
		return nil, nil
	}

	uf := newUnionFind()
	compIDs := make(map[int64]*componentExternalIDs, len(items))
	byID := make(map[int64]*auditCandidate, len(items))
	for _, c := range items {
		uf.add(c.id)
		compIDs[c.id] = newComponentExternalIDs(c)
		byID[c.id] = c
	}

	unionBucket := func(memberIDs []int64, allowDifferentAniList bool) bool {
		if len(memberIDs) < 2 {
			return false
		}
		// Collect unique component roots represented in this bucket in deterministic order.
		var roots []int64
		seenRoot := map[int64]struct{}{}
		for _, id := range memberIDs {
			root := uf.find(id)
			if _, ok := seenRoot[root]; !ok {
				seenRoot[root] = struct{}{}
				roots = append(roots, root)
			}
		}
		if len(roots) < 2 {
			return false
		}
		// Conflicting ID guard: reject the entire bucket if any two distinct
		// components carry conflicting non-empty external IDs.
		for i := 0; i < len(roots); i++ {
			for j := i + 1; j < len(roots); j++ {
				if componentsConflict(compIDs[roots[i]], compIDs[roots[j]], allowDifferentAniList) {
					return false
				}
			}
		}
		anchor := roots[0]
		for _, root := range roots[1:] {
			curAnchor := uf.find(anchor)
			curOther := uf.find(root)
			if curAnchor == curOther {
				continue
			}
			uf.union(curAnchor, curOther)
			newRoot := uf.find(curAnchor)
			lostRoot := curAnchor
			if newRoot == curAnchor {
				lostRoot = curOther
			}
			compIDs[newRoot].mergeFrom(compIDs[lostRoot])
			delete(compIDs, lostRoot)
		}
		return true
	}

	// Build external-ID buckets in deterministic key order.
	imdbBuckets := map[string][]int64{}
	tvdbBuckets := map[int64][]int64{}
	tmdbBuckets := map[int64][]int64{}
	anilistBuckets := map[int64][]int64{}
	var imdbKeys []string
	var tvdbKeys, tmdbKeys, anilistKeys []int64

	for _, c := range items {
		if c.imdbID != "" {
			if _, ok := imdbBuckets[c.imdbID]; !ok {
				imdbKeys = append(imdbKeys, c.imdbID)
			}
			imdbBuckets[c.imdbID] = append(imdbBuckets[c.imdbID], c.id)
		}
		if c.tvdbID > 0 {
			if _, ok := tvdbBuckets[c.tvdbID]; !ok {
				tvdbKeys = append(tvdbKeys, c.tvdbID)
			}
			tvdbBuckets[c.tvdbID] = append(tvdbBuckets[c.tvdbID], c.id)
		}
		if c.tmdbID > 0 {
			if _, ok := tmdbBuckets[c.tmdbID]; !ok {
				tmdbKeys = append(tmdbKeys, c.tmdbID)
			}
			tmdbBuckets[c.tmdbID] = append(tmdbBuckets[c.tmdbID], c.id)
		}
		if !onlyConfirmedSeries && c.anilistID > 0 {
			if _, ok := anilistBuckets[c.anilistID]; !ok {
				anilistKeys = append(anilistKeys, c.anilistID)
			}
			anilistBuckets[c.anilistID] = append(anilistBuckets[c.anilistID], c.id)
		}
	}

	slices.Sort(imdbKeys)
	slices.Sort(tvdbKeys)
	slices.Sort(tmdbKeys)
	slices.Sort(anilistKeys)

	// Series sharing TMDB/TVDB/IMDb may legitimately represent split anime seasons
	// with distinct AniList IDs; movies must never conflict on AniList ID either.
	allowSplitAniList := titleType == model.TitleTypeSeries

	for _, k := range tmdbKeys {
		unionBucket(tmdbBuckets[k], allowSplitAniList)
	}
	for _, k := range tvdbKeys {
		unionBucket(tvdbBuckets[k], allowSplitAniList)
	}
	for _, k := range imdbKeys {
		unionBucket(imdbBuckets[k], allowSplitAniList)
	}
	for _, k := range anilistKeys {
		unionBucket(anilistBuckets[k], false)
	}

	// Normalized title name + non-zero year fallback for unconfirmed / ID-less titles.
	nameBuckets := map[nameYearKey]*nameYearBucket{}
	var nameKeys []nameYearKey

	if !onlyConfirmedSeries {
		for _, c := range items {
			if c.year <= 0 {
				continue // Year=0 guard: never match entries with year == 0 via name fallback.
			}
			for _, n := range c.names {
				key := nameYearKey{norm: n.norm, year: c.year}
				b, ok := nameBuckets[key]
				if !ok {
					b = &nameYearBucket{display: n.raw}
					nameBuckets[key] = b
					nameKeys = append(nameKeys, key)
				}
				b.ids = append(b.ids, c.id)
			}
		}
		slices.SortFunc(nameKeys, func(a, b nameYearKey) int {
			if c := cmp.Compare(a.year, b.year); c != 0 {
				return c
			}
			return cmp.Compare(a.norm, b.norm)
		})
		for _, k := range nameKeys {
			unionBucket(nameBuckets[k].ids, false)
		}
	}

	components := map[int64][]int64{}
	for _, c := range items {
		root := uf.find(c.id)
		components[root] = append(components[root], c.id)
	}

	var groups []DuplicateGroup
	for _, ids := range components {
		if len(ids) < 2 {
			continue
		}
		slices.Sort(ids)
		sharedID := pickComponentSharedID(ids, byID, nameKeys, nameBuckets, onlyConfirmedSeries)
		group := DuplicateGroup{SharedID: sharedID}
		for _, id := range ids {
			t, err := r.titleByID(id)
			if err != nil {
				return nil, err
			}
			group.Titles = append(group.Titles, *t)
		}
		groups = append(groups, group)
	}

	return groups, nil
}

type nameYearKey struct {
	norm string
	year int
}

type nameYearBucket struct {
	display string
	ids     []int64
}

func pickComponentSharedID(ids []int64, byID map[int64]*auditCandidate, nameKeys []nameYearKey, nameBuckets map[nameYearKey]*nameYearBucket, onlyConfirmedSeries bool) string {
	imdbCounts := map[string]int{}
	tvdbCounts := map[int64]int{}
	tmdbCounts := map[int64]int{}
	anilistCounts := map[int64]int{}

	for _, id := range ids {
		c := byID[id]
		if c.imdbID != "" {
			imdbCounts[c.imdbID]++
			if imdbCounts[c.imdbID] >= 2 {
				return "imdb:" + c.imdbID
			}
		}
	}
	for _, id := range ids {
		c := byID[id]
		if c.tvdbID > 0 {
			tvdbCounts[c.tvdbID]++
			if tvdbCounts[c.tvdbID] >= 2 {
				return "tvdb:" + strconv.FormatInt(c.tvdbID, 10)
			}
		}
	}
	for _, id := range ids {
		c := byID[id]
		if c.tmdbID > 0 {
			tmdbCounts[c.tmdbID]++
			if tmdbCounts[c.tmdbID] >= 2 {
				return "tmdb:" + strconv.FormatInt(c.tmdbID, 10)
			}
		}
	}
	if !onlyConfirmedSeries {
		for _, id := range ids {
			c := byID[id]
			if c.anilistID > 0 {
				anilistCounts[c.anilistID]++
				if anilistCounts[c.anilistID] >= 2 {
					return "anilist:" + strconv.FormatInt(c.anilistID, 10)
				}
			}
		}
		memberSet := make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			memberSet[id] = struct{}{}
		}
		for _, k := range nameKeys {
			b := nameBuckets[k]
			count := 0
			for _, bid := range b.ids {
				if _, ok := memberSet[bid]; ok {
					count++
				}
			}
			if count >= 2 {
				return fmt.Sprintf("name:%s (%d)", b.display, k.year)
			}
		}
	}
	return ""
}

// titleByID loads a full title via a fresh TitleRepository over the same handle.
func (r *SeasonAuditRepository) titleByID(id int64) (*model.Title, error) {
	t, err := NewTitleRepository(r.db).GetByID(id)
	if err != nil {
		return nil, fmt.Errorf("season_audit: load title %d: %w", id, err)
	}
	return t, nil
}

// IsDismissed reports whether the (source, target) attachment pair has been
// dismissed by the user.
func (r *SeasonAuditRepository) IsDismissed(sourceID, targetID int64) (bool, error) {
	var exists bool
	err := r.db.QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM season_audit_dismissals
			WHERE source_title_id = ? AND target_title_id = ?
		)`, sourceID, targetID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("season_audit: is dismissed: %w", err)
	}
	return exists, nil
}

// unionFind is a minimal disjoint-set structure over int64 title ids.
type unionFind struct {
	parent map[int64]int64
}

func newUnionFind() *unionFind { return &unionFind{parent: map[int64]int64{}} }

func (u *unionFind) add(x int64) {
	if _, ok := u.parent[x]; !ok {
		u.parent[x] = x
	}
}

func (u *unionFind) find(x int64) int64 {
	u.add(x)
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]] // path compression
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int64) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		u.parent[ra] = rb
	}
}
