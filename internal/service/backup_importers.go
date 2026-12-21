package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

const (
	backupFormatTrackarrV2    = "Trackarr JSON v2"
	backupFormatSimkl         = "Simkl"
	backupFormatTrackarrCSV   = "Trackarr CSV"
	backupFormatIMDbCSV       = "IMDb CSV"
	backupFormatLetterboxdCSV = "Letterboxd CSV"
	backupFormatLetterboxdZIP = "Letterboxd ZIP"

	maxImportedNoteRunes = 10000
)

var (
	utf8BOM  = []byte{0xEF, 0xBB, 0xBF}
	imdbIDRe = regexp.MustCompile(`^tt\d+$`)
)

type namedCSVFile struct {
	name    string
	rows    [][]string
	headers map[string]int
}

type imdbEnrichmentTask struct {
	titleID int64
	name    string
	year    int
	tType   model.TitleType
	imdbID  string
}

type letterboxdEntry struct {
	name          string
	year          int
	status        model.TitleStatus
	myRating      *int
	lastWatchedAt *time.Time
	review        string
}

func parseCSVRecords(data []byte) ([][]string, map[string]int, error) {
	cleaned := bytes.TrimPrefix(data, utf8BOM)
	r := csv.NewReader(bytes.NewReader(cleaned))
	r.TrimLeadingSpace = true
	r.LazyQuotes = true
	r.FieldsPerRecord = -1

	rows, err := r.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("parse csv: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("csv file is empty or has no headers")
	}

	headers := make(map[string]int, len(rows[0]))
	for i, col := range rows[0] {
		headers[strings.ToLower(strings.TrimSpace(col))] = i
	}
	return rows, headers, nil
}

func getCSVCol(row []string, headers map[string]int, names ...string) string {
	for _, name := range names {
		if idx, ok := headers[strings.ToLower(name)]; ok && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
	}
	return ""
}

func isBlankCSVRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func hasIMDbHeaders(headers map[string]int) bool {
	_, hasConst := headers["const"]
	_, hasType := headers["title type"]
	_, hasRating := headers["your rating"]
	_, hasDate := headers["date rated"]
	return hasConst && hasType && hasRating && hasDate
}

func hasLetterboxdHeaders(headers map[string]int) bool {
	_, ok := headers["letterboxd uri"]
	return ok
}

func isLetterboxdZIPFilename(entryName string) bool {
	switch normalizedBaseName(entryName) {
	case "watched.csv", "ratings.csv", "watchlist.csv", "reviews.csv":
		return true
	default:
		return false
	}
}

func normalizedBaseName(name string) string {
	return strings.ToLower(path.Base(strings.ReplaceAll(name, "\\", "/")))
}

func parseClampedYear(raw string) int {
	year, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || year < 0 || year > 2100 {
		return 0
	}
	return year
}

func parseISODate(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func parseIMDbDate(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if t := parseISODate(s); t != nil {
		return t
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func parseIMDbTitleType(raw string) (model.TitleType, bool) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	normalized = strings.ReplaceAll(normalized, "-", " ")
	normalized = strings.ReplaceAll(normalized, "_", " ")
	normalized = strings.Join(strings.Fields(normalized), " ")

	switch normalized {
	case "movie", "tv movie", "short", "video":
		return model.TitleTypeMovie, true
	case "tv series", "tv mini series", "tv miniseries", "tvminiseries", "tv special", "tv episode":
		return model.TitleTypeSeries, true
	default:
		return "", false
	}
}

func parseIMDbRating(raw string) *int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	r, err := strconv.Atoi(s)
	if err != nil || r < 1 || r > 10 {
		return nil
	}
	return &r
}

func parseLetterboxdRating(raw string) *int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return nil
	}
	scaled := int(math.Round(v * 2))
	if scaled < 1 {
		scaled = 1
	} else if scaled > 10 {
		scaled = 10
	}
	return &scaled
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func formatImportMessage(dryRun bool, created, skipped int) string {
	if dryRun {
		return fmt.Sprintf("%d titles ready to import, %d already in library", created, skipped)
	}
	return fmt.Sprintf("Successfully imported %d titles (%d skipped)", created, skipped)
}

func (s *BackupService) importIMDbCSV(ctx context.Context, rows [][]string, headers map[string]int, dryRun bool) (*BackupSummaryResult, error) {
	if len(rows) < 2 {
		return &BackupSummaryResult{
			DryRun:  dryRun,
			Format:  backupFormatIMDbCSV,
			Message: "No titles found in uploaded file",
		}, nil
	}

	seen := make(map[string]struct{})
	var created, skipped, errCount int
	var toEnqueue []imdbEnrichmentTask

	for _, row := range rows[1:] {
		if isBlankCSVRow(row) {
			continue
		}

		name := getCSVCol(row, headers, "title")
		origTitle := getCSVCol(row, headers, "original title")
		if name == "" {
			name = origTitle
		}
		if name == "" {
			errCount++
			continue
		}

		titleType, ok := parseIMDbTitleType(getCSVCol(row, headers, "title type"))
		if !ok {
			errCount++
			continue
		}

		year := parseClampedYear(getCSVCol(row, headers, "year"))

		var imdbID *string
		if rawConst := getCSVCol(row, headers, "const"); imdbIDRe.MatchString(rawConst) {
			c := rawConst
			imdbID = &c
		}

		myRating := parseIMDbRating(getCSVCol(row, headers, "your rating"))
		lastWatchedAt := parseIMDbDate(getCSVCol(row, headers, "date rated"))
		status := model.TitleStatusPlanToWatch
		if myRating != nil || lastWatchedAt != nil {
			status = model.TitleStatusCompleted
		}

		var dedupKey string
		if imdbID != nil {
			dedupKey = "imdb:" + *imdbID
		} else {
			dedupKey = fmt.Sprintf("name:%s|%s|%d", titleType, strings.ToLower(name), year)
		}
		if _, dup := seen[dedupKey]; dup {
			skipped++
			continue
		}
		seen[dedupKey] = struct{}{}

		if dryRun {
			existing, err := findExistingIMDbTitle(s.titleRepo, imdbID, name, titleType, year)
			if err != nil {
				return nil, fmt.Errorf("lookup imdb title %q: %w", name, err)
			}
			if existing != nil {
				skipped++
			} else {
				created++
			}
			continue
		}

		var enrich *imdbEnrichmentTask
		var itemSkipped bool
		err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
			tr := repository.NewTitleRepository(tx)
			existing, lookupErr := findExistingIMDbTitle(tr, imdbID, name, titleType, year)
			if lookupErr != nil {
				return lookupErr
			}
			if existing != nil {
				itemSkipped = true
				return nil
			}

			matchSource := "imdb_csv"
			matchStatus := model.MatchStatusPendingReview
			if imdbID != nil {
				matchStatus = model.MatchStatusConfirmed
			}
			var origPtr *string
			if origTitle != "" {
				o := origTitle
				origPtr = &o
			}

			title := &model.Title{
				Type:          titleType,
				Year:          year,
				IMDBID:        imdbID,
				MyRating:      myRating,
				Status:        status,
				MatchStatus:   matchStatus,
				MatchSource:   &matchSource,
				OriginalTitle: origPtr,
				ArrIgnored:    true,
			}
			names := []model.TitleName{{Name: name, Language: "en", IsPrimary: true}}

			tw := repository.NewTitleWriter(tx)
			newID, createErr := tw.Create(ctx, title, names)
			if createErr != nil {
				return fmt.Errorf("create imdb title %q: %w", name, createErr)
			}
			if lastWatchedAt != nil {
				if tsErr := tw.UpdateLastWatchedAt(ctx, newID, *lastWatchedAt); tsErr != nil {
					return tsErr
				}
			}
			if imdbID != nil {
				enrich = &imdbEnrichmentTask{
					titleID: newID,
					name:    name,
					year:    year,
					tType:   titleType,
					imdbID:  *imdbID,
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("import imdb title %q: %w", name, err)
		}

		if itemSkipped {
			skipped++
			continue
		}
		created++
		if enrich != nil {
			toEnqueue = append(toEnqueue, *enrich)
		}
	}

	// Post-commit enrichment enqueues (never nested inside title creation tx).
	for _, task := range toEnqueue {
		s.enqueueIMDbEnrichment(ctx, task)
	}

	total := created + skipped + errCount
	if total == 0 {
		return &BackupSummaryResult{
			DryRun:  dryRun,
			Format:  backupFormatIMDbCSV,
			Message: "No titles found in uploaded file",
		}, nil
	}

	return &BackupSummaryResult{
		DryRun:  dryRun,
		Created: created,
		Skipped: skipped,
		Errors:  errCount,
		Total:   total,
		Format:  backupFormatIMDbCSV,
		Message: formatImportMessage(dryRun, created, skipped),
	}, nil
}

func findExistingIMDbTitle(titles *repository.TitleRepository, imdbID *string, name string, titleType model.TitleType, year int) (*model.Title, error) {
	if imdbID != nil {
		existing, err := titles.FindByExternalID(imdbID, nil, nil, nil, nil, &titleType)
		if err == nil && existing != nil {
			return existing, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	existing, err := titles.FindByNameAndType(name, titleType, year)
	if err == nil && existing != nil {
		return existing, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return nil, nil
}

func (s *BackupService) enqueueIMDbEnrichment(ctx context.Context, task imdbEnrichmentTask) {
	if s.tasks == nil {
		return
	}
	payload, err := json.Marshal(EnrichmentPayload{
		TitleID:       task.titleID,
		TitleName:     task.name,
		Year:          task.year,
		TitleType:     task.tType,
		IMDBID:        task.imdbID,
		PreserveMatch: true,
	})
	if err != nil {
		slog.Warn("imdb import: marshal enrichment payload failed", "title_id", task.titleID, "err", err)
		return
	}
	dedupKey := fmt.Sprintf("enrichment:%d", task.titleID)
	if err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		_, enqueueErr := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeEnrichment, string(payload), &dedupKey)
		return enqueueErr
	}); err != nil {
		slog.Warn("imdb import: enqueue enrichment failed", "title_id", task.titleID, "err", err)
	}
}

func (s *BackupService) importLetterboxdCSV(ctx context.Context, rows [][]string, headers map[string]int, filename string, dryRun bool) (*BackupSummaryResult, error) {
	return s.importLetterboxdFiles(ctx, []namedCSVFile{{name: filename, rows: rows, headers: headers}}, backupFormatLetterboxdCSV, dryRun)
}

func (s *BackupService) importLetterboxdZIP(ctx context.Context, files []namedCSVFile, dryRun bool) (*BackupSummaryResult, error) {
	return s.importLetterboxdFiles(ctx, files, backupFormatLetterboxdZIP, dryRun)
}

func letterboxdRowStatus(filename string, ratingRaw, reviewRaw, watchedDateRaw string) model.TitleStatus {
	switch normalizedBaseName(filename) {
	case "watchlist.csv":
		return model.TitleStatusPlanToWatch
	case "watched.csv", "ratings.csv", "reviews.csv":
		return model.TitleStatusCompleted
	default:
		if ratingRaw != "" || reviewRaw != "" || watchedDateRaw != "" {
			return model.TitleStatusCompleted
		}
		return model.TitleStatusPlanToWatch
	}
}

func mergeLetterboxdFiles(files []namedCSVFile) ([]*letterboxdEntry, int) {
	merged := make(map[string]*letterboxdEntry)
	var ordered []*letterboxdEntry
	var errCount int

	for _, f := range files {
		if len(f.rows) < 2 {
			continue
		}
		for _, row := range f.rows[1:] {
			if isBlankCSVRow(row) {
				continue
			}

			name := getCSVCol(row, f.headers, "name")
			if name == "" {
				errCount++
				continue
			}

			year := parseClampedYear(getCSVCol(row, f.headers, "year"))
			uri := strings.ToLower(getCSVCol(row, f.headers, "letterboxd uri"))
			ratingRaw := getCSVCol(row, f.headers, "rating")
			reviewRaw := getCSVCol(row, f.headers, "review")
			watchedDateRaw := getCSVCol(row, f.headers, "watched date")
			dateRaw := getCSVCol(row, f.headers, "date")

			status := letterboxdRowStatus(f.name, ratingRaw, reviewRaw, watchedDateRaw)
			rating := parseLetterboxdRating(ratingRaw)

			parsedDate := parseISODate(watchedDateRaw)
			if parsedDate == nil {
				parsedDate = parseISODate(dateRaw)
			}

			var review string
			if reviewRaw != "" {
				review = truncateRunes(reviewRaw, maxImportedNoteRunes)
			}

			var key string
			if uri != "" {
				key = "uri:" + uri
			} else {
				key = fmt.Sprintf("name:%s|%d", strings.ToLower(name), year)
			}

			existing, ok := merged[key]
			if !ok {
				entry := &letterboxdEntry{
					name:          name,
					year:          year,
					status:        status,
					myRating:      rating,
					lastWatchedAt: parsedDate,
					review:        review,
				}
				merged[key] = entry
				ordered = append(ordered, entry)
				continue
			}

			// Any presence in watched/ratings/reviews overrides watchlist status.
			if status == model.TitleStatusCompleted {
				existing.status = model.TitleStatusCompleted
			}
			if rating != nil {
				existing.myRating = rating
			}
			if parsedDate != nil && (existing.lastWatchedAt == nil || parsedDate.After(*existing.lastWatchedAt)) {
				existing.lastWatchedAt = parsedDate
			}
			if existing.review == "" && review != "" {
				existing.review = review
			}
		}
	}

	return ordered, errCount
}

func (s *BackupService) importLetterboxdFiles(ctx context.Context, files []namedCSVFile, format string, dryRun bool) (*BackupSummaryResult, error) {
	entries, errCount := mergeLetterboxdFiles(files)
	if len(entries) == 0 && errCount == 0 {
		return &BackupSummaryResult{
			DryRun:  dryRun,
			Format:  format,
			Message: "No titles found in uploaded file",
		}, nil
	}

	var created, skipped int

	for _, entry := range entries {
		if dryRun {
			existing, err := s.titleRepo.FindByNameAndType(entry.name, model.TitleTypeMovie, entry.year)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("lookup letterboxd movie %q: %w", entry.name, err)
			}
			if existing != nil {
				skipped++
			} else {
				created++
			}
			continue
		}

		var itemSkipped bool
		err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
			tr := repository.NewTitleRepository(tx)
			tw := repository.NewTitleWriter(tx)

			existing, lookupErr := tr.FindByNameAndType(entry.name, model.TitleTypeMovie, entry.year)
			if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
				return lookupErr
			}
			if existing != nil {
				itemSkipped = true
				// Only fill empty/whitespace local personal_notes; never overwrite user notes.
				if entry.review != "" && (existing.PersonalNotes == nil || strings.TrimSpace(*existing.PersonalNotes) == "") {
					note := entry.review
					if updateErr := tw.Update(ctx, existing.ID, repository.TitleUpdate{PersonalNotes: &note}); updateErr != nil {
						return updateErr
					}
				}
				return nil
			}

			matchSource := "letterboxd"
			title := &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        entry.year,
				MyRating:    entry.myRating,
				Status:      entry.status,
				MatchStatus: model.MatchStatusPendingReview,
				MatchSource: &matchSource,
				ArrIgnored:  true,
			}
			names := []model.TitleName{{Name: entry.name, Language: "en", IsPrimary: true}}

			newID, createErr := tw.Create(ctx, title, names)
			if createErr != nil {
				return fmt.Errorf("create letterboxd movie %q: %w", entry.name, createErr)
			}
			if entry.lastWatchedAt != nil {
				if tsErr := tw.UpdateLastWatchedAt(ctx, newID, *entry.lastWatchedAt); tsErr != nil {
					return tsErr
				}
			}
			if entry.review != "" {
				note := entry.review
				if updateErr := tw.Update(ctx, newID, repository.TitleUpdate{PersonalNotes: &note}); updateErr != nil {
					return updateErr
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("import letterboxd movie %q: %w", entry.name, err)
		}

		if itemSkipped {
			skipped++
		} else {
			created++
		}
	}

	return &BackupSummaryResult{
		DryRun:  dryRun,
		Created: created,
		Skipped: skipped,
		Errors:  errCount,
		Total:   created + skipped + errCount,
		Format:  format,
		Message: formatImportMessage(dryRun, created, skipped),
	}, nil
}
