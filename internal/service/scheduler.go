package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

// Allowlisted scheduler job names that can be triggered manually via RunJobNow.
const (
	SchedulerJobCoversFetch       = "covers_fetch"
	SchedulerJobExtendedCredits   = "extended_credits"
	SchedulerJobJellyfinUnwatched = "jellyfin_unwatched"
	SchedulerJobMaintenance       = "maintenance"
	SchedulerJobMetadataRefresh   = "metadata_refresh"
)

var runnableSchedulerJobs = []string{
	SchedulerJobCoversFetch,
	SchedulerJobExtendedCredits,
	SchedulerJobJellyfinUnwatched,
	SchedulerJobMaintenance,
	SchedulerJobMetadataRefresh,
}

// Errors returned by Scheduler.RunJobNow.
var (
	ErrUnknownSchedulerJob = errors.New("unknown or non-runnable scheduler job")
	ErrSchedulerJobRunning = errors.New("scheduler job is already running")
)

// IsRunnableSchedulerJob reports whether job is in the manual-trigger allowlist.
func IsRunnableSchedulerJob(job string) bool {
	return slices.Contains(runnableSchedulerJobs, job)
}

// RunnableSchedulerJobs returns a sorted copy of the allowlisted manual-trigger job names.
func RunnableSchedulerJobs() []string {
	return slices.Clone(runnableSchedulerJobs)
}

// MetadataSyncer defines the metadata sync methods invoked by the Scheduler.
type MetadataSyncer interface {
	RefreshTitles(ctx context.Context) []RefreshResult
}

// ExtendedCreditsCatchUpper defines incremental extended credits backfill
// invoked by the Scheduler for completed and dropped titles.
type ExtendedCreditsCatchUpper interface {
	CatchUpExtendedCredits(ctx context.Context) int
}

// CoverSyncer defines the cover maintenance methods invoked by the Scheduler.
type CoverSyncer interface {
	FetchMissingCovers(ctx context.Context) int
	CleanupUnusedCovers(ctx context.Context, day time.Weekday)
}

// JellyfinMovieSyncer defines the unwatched Jellyfin movie sync method invoked by the Scheduler.
type JellyfinMovieSyncer interface {
	SyncUnwatchedMovies(ctx context.Context) (JellyfinMovieSyncSummary, error)
}

const quietHoursTickInterval = time.Minute

// JellyfinMediaSyncer defines the generalized unwatched Jellyfin media (movies and series) sync method.
type JellyfinMediaSyncer interface {
	SyncUnwatchedMedia(ctx context.Context) (JellyfinMovieSyncSummary, error)
}

// NotificationDigestProcessor defines periodic Quiet Hours digest processing
// invoked by the Scheduler.
type NotificationDigestProcessor interface {
	ProcessQuietHoursDigest(ctx context.Context) error
}

// SchedulerJobStatus captures the latest execution telemetry for a scheduled job.
type SchedulerJobStatus struct {
	Job        string    `json:"job"`
	LastRunAt  time.Time `json:"last_run_at"`
	DurationMs int64     `json:"duration_ms"`
	Status     string    `json:"status"` // "ok" | "error" | "skipped"
	Summary    string    `json:"summary,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
}

// Scheduler orchestrates periodic background jobs (daily metadata refresh,
// periodic missing cover fetch, weekly unused cover cleanup, and annual wrapped checks).
type Scheduler struct {
	writeDB             *sql.DB
	syncSvc             MetadataSyncer
	creditsCatchUpper   ExtendedCreditsCatchUpper
	covers              CoverSyncer
	statsRepo           *repository.StatsRepository
	wrappedRepo         *repository.WrappedRepository
	backupSvc           *BackupService
	jellyfinSyncer      JellyfinMovieSyncer
	jellyfinMediaSyncer JellyfinMediaSyncer
	notifDigest         NotificationDigestProcessor
	dataDir             string
	shutdownWG          *sync.WaitGroup
	histMu              sync.RWMutex
	jobHistory          map[string]SchedulerJobStatus
	jobMuLock           sync.Mutex
	jobMu               map[string]*sync.Mutex
}

// SetBackupService configures automated daily SQLite + JSON backups in <dataDir>/backups.
func (s *Scheduler) SetBackupService(backupSvc *BackupService, dataDir string) {
	if s == nil {
		return
	}
	s.backupSvc = backupSvc
	s.dataDir = dataDir
}

// SetJellyfinMovieSyncer configures periodic unwatched movie synchronization from Jellyfin.
// If syncer also implements JellyfinMediaSyncer, unwatched series are synced as well.
func (s *Scheduler) SetJellyfinMovieSyncer(syncer JellyfinMovieSyncer) {
	if s == nil {
		return
	}
	s.jellyfinSyncer = syncer
	if ms, ok := syncer.(JellyfinMediaSyncer); ok {
		s.jellyfinMediaSyncer = ms
	} else {
		s.jellyfinMediaSyncer = nil
	}
}

// SetJellyfinMediaSyncer configures periodic unwatched movie and series synchronization from Jellyfin.
func (s *Scheduler) SetJellyfinMediaSyncer(syncer JellyfinMediaSyncer) {
	if s == nil {
		return
	}
	s.jellyfinMediaSyncer = syncer
	if ms, ok := syncer.(JellyfinMovieSyncer); ok {
		s.jellyfinSyncer = ms
	} else {
		s.jellyfinSyncer = nil
	}
}

// SetExtendedCreditsCatchUpper configures incremental extended credits backfill.
func (s *Scheduler) SetExtendedCreditsCatchUpper(catchUpper ExtendedCreditsCatchUpper) {
	if s == nil {
		return
	}
	s.creditsCatchUpper = catchUpper
}

// SetNotificationDigest configures periodic Quiet Hours deferred-notification digest processing.
func (s *Scheduler) SetNotificationDigest(p NotificationDigestProcessor) {
	if s == nil {
		return
	}
	s.notifDigest = p
}

// NewScheduler creates a new background job scheduler.
func NewScheduler(
	writeDB *sql.DB,
	syncSvc MetadataSyncer,
	covers CoverSyncer,
	statsRepo *repository.StatsRepository,
	wrappedRepo *repository.WrappedRepository,
) *Scheduler {
	if statsRepo == nil && writeDB != nil {
		statsRepo = repository.NewStatsRepository(writeDB)
	}
	if wrappedRepo == nil && writeDB != nil {
		wrappedRepo = repository.NewWrappedRepository(writeDB)
	}
	var creditsCatchUpper ExtendedCreditsCatchUpper
	if cu, ok := syncSvc.(ExtendedCreditsCatchUpper); ok {
		creditsCatchUpper = cu
	}
	return &Scheduler{
		writeDB:           writeDB,
		syncSvc:           syncSvc,
		creditsCatchUpper: creditsCatchUpper,
		covers:            covers,
		statsRepo:         statsRepo,
		wrappedRepo:       wrappedRepo,
		jobHistory:        make(map[string]SchedulerJobStatus),
		jobMu:             make(map[string]*sync.Mutex),
	}
}

func (s *Scheduler) jobLock(job string) *sync.Mutex {
	s.jobMuLock.Lock()
	defer s.jobMuLock.Unlock()
	if s.jobMu == nil {
		s.jobMu = make(map[string]*sync.Mutex)
	}
	mu, ok := s.jobMu[job]
	if !ok {
		mu = &sync.Mutex{}
		s.jobMu[job] = mu
	}
	return mu
}

// RunJobNow triggers an allowlisted scheduler job asynchronously under its
// per-job mutex and shutdown WaitGroup. Returns ErrUnknownSchedulerJob for
// nil receivers or non-allowlisted jobs, and ErrSchedulerJobRunning if the job
// is already active (manual or scheduled).
func (s *Scheduler) RunJobNow(ctx context.Context, jobName string) error {
	if s == nil || !IsRunnableSchedulerJob(jobName) {
		return ErrUnknownSchedulerJob
	}
	mu := s.jobLock(jobName)
	if !mu.TryLock() {
		return ErrSchedulerJobRunning
	}
	if ctx == nil {
		ctx = context.Background()
	}
	wg := s.shutdownWG
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		start := time.Now()
		// Release wg last so callers waiting on shutdownWG see both recorded
		// job history and an unlocked per-job mutex.
		if wg != nil {
			defer wg.Done()
		}
		defer mu.Unlock()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("scheduler: panic in manual job %s: %v", jobName, r)
				s.recordJob(jobName, start, "error", "", fmt.Sprintf("panic: %v", r))
			}
		}()

		if ctx.Err() != nil {
			return
		}
		s.runManualJobUnlocked(ctx, jobName, start)
	}()
	return nil
}

func (s *Scheduler) runManualJobUnlocked(ctx context.Context, jobName string, start time.Time) {
	switch jobName {
	case SchedulerJobCoversFetch:
		if s.covers == nil {
			s.recordJob(jobName, start, "skipped", "not configured", "")
			return
		}
		s.fetchMissingCoversUnlocked(ctx)
	case SchedulerJobExtendedCredits:
		if s.creditsCatchUpper == nil {
			s.recordJob(jobName, start, "skipped", "not configured", "")
			return
		}
		s.catchUpExtendedCreditsUnlocked(ctx)
	case SchedulerJobJellyfinUnwatched:
		if s.jellyfinMediaSyncer == nil && s.jellyfinSyncer == nil {
			s.recordJob(jobName, start, "skipped", "not configured", "")
			return
		}
		s.syncJellyfinMoviesUnlocked(ctx)
	case SchedulerJobMaintenance:
		if s.writeDB == nil {
			s.recordJob(jobName, start, "skipped", "not configured", "")
			return
		}
		s.runMaintenanceUnlocked(ctx)
	case SchedulerJobMetadataRefresh:
		if s.syncSvc == nil {
			s.recordJob(jobName, start, "skipped", "not configured", "")
			return
		}
		s.refreshMetadataUnlocked(ctx, "scheduler: starting manual title refresh")
	}
}

func (s *Scheduler) recordJob(job string, start time.Time, status, summary, errMsg string) {
	if s == nil {
		return
	}
	s.histMu.Lock()
	defer s.histMu.Unlock()
	if s.jobHistory == nil {
		s.jobHistory = make(map[string]SchedulerJobStatus)
	}
	s.jobHistory[job] = SchedulerJobStatus{
		Job:        job,
		LastRunAt:  start.UTC(),
		DurationMs: time.Since(start).Milliseconds(),
		Status:     status,
		Summary:    summary,
		LastError:  errMsg,
	}
}

// JobStatuses returns a deterministic snapshot of the latest recorded status for each scheduled job.
func (s *Scheduler) JobStatuses() []SchedulerJobStatus {
	if s == nil {
		return []SchedulerJobStatus{}
	}
	s.histMu.RLock()
	defer s.histMu.RUnlock()
	out := make([]SchedulerJobStatus, 0, len(s.jobHistory))
	for _, st := range s.jobHistory {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Job < out[j].Job
	})
	return out
}

// SetShutdownWG registers a WaitGroup the scheduler goroutine increments on start
// and decrements on exit.
func (s *Scheduler) SetShutdownWG(wg *sync.WaitGroup) {
	if s == nil {
		return
	}
	s.shutdownWG = wg
}

// Start launches the background recurring jobs on the given interval.
func (s *Scheduler) Start(ctx context.Context, interval time.Duration) {
	if s == nil {
		return
	}

	s.startDailyMaintenance(ctx)
	s.startQuietHoursTicker(ctx, quietHoursTickInterval)

	if s.shutdownWG != nil {
		s.shutdownWG.Add(1)
	}
	go func() {
		if s.shutdownWG != nil {
			defer s.shutdownWG.Done()
		}
		// Outer loop restarts the ticker after a panic so a single bad iteration
		// cannot silently kill the schedule.
		for {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("scheduler: panic in ticker loop: %v", r)
						time.Sleep(30 * time.Second)
					}
				}()

				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
				}

				s.runInitialPass(ctx)

				ticker := time.NewTicker(interval)
				defer ticker.Stop()

				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						s.runScheduledPass(ctx)
					}
				}
			}()

			if ctx.Err() != nil {
				return
			}
		}
	}()
}

func (s *Scheduler) startDailyMaintenance(ctx context.Context) {
	if s.shutdownWG != nil {
		s.shutdownWG.Add(1)
	}
	go func() {
		if s.shutdownWG != nil {
			defer s.shutdownWG.Done()
		}
		for {
			delay := nextDailyMaintenance(time.Now())
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				s.RunMaintenance(ctx)
			}
		}
	}()
}

func (s *Scheduler) startQuietHoursTicker(ctx context.Context, interval time.Duration) {
	if s == nil || s.notifDigest == nil {
		return
	}
	if interval <= 0 {
		interval = quietHoursTickInterval
	}
	if s.shutdownWG != nil {
		s.shutdownWG.Add(1)
	}
	go func() {
		if s.shutdownWG != nil {
			defer s.shutdownWG.Done()
		}
		// Outer loop restarts the ticker after a panic so a single bad tick
		// cannot silently stop morning digest delivery.
		for {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("scheduler: panic in quiet hours ticker: %v", r)
					}
				}()

				ticker := time.NewTicker(interval)
				defer ticker.Stop()

				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if ctx.Err() != nil {
							return
						}
						if err := s.notifDigest.ProcessQuietHoursDigest(ctx); err != nil {
							log.Printf("scheduler: quiet hours digest error: %v", err)
						}
					}
				}
			}()

			if ctx.Err() != nil {
				return
			}
		}
	}()
}

// nextDailyMaintenance returns the duration until the next 04:30.
func nextDailyMaintenance(now time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), 4, 30, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(now)
}

// RunMaintenance purges dead/completed tasks older than 14 days and triggers a PASSIVE WAL checkpoint.
func (s *Scheduler) RunMaintenance(ctx context.Context) {
	if s == nil || s.writeDB == nil {
		return
	}
	mu := s.jobLock(SchedulerJobMaintenance)
	if !mu.TryLock() {
		log.Printf("scheduler: skipping %s (already running)", SchedulerJobMaintenance)
		return
	}
	defer mu.Unlock()
	s.runMaintenanceUnlocked(ctx)
}

func (s *Scheduler) runMaintenanceUnlocked(ctx context.Context) {
	if s == nil || s.writeDB == nil {
		return
	}
	start := time.Now()
	var errMsgs []string

	var purged int64
	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		var txErr error
		purged, txErr = repository.NewTaskWriter(tx).PurgeCompletedTasks(ctx, 14*24*time.Hour)
		return txErr
	})
	if err != nil {
		log.Printf("scheduler: purge completed tasks failed: %v", err)
		errMsgs = append(errMsgs, fmt.Sprintf("purge: %v", err))
	} else if purged > 0 {
		log.Printf("scheduler: purged %d old tasks", purged)
	}

	if _, err := s.writeDB.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)"); err != nil {
		log.Printf("scheduler: wal_checkpoint failed: %v", err)
		errMsgs = append(errMsgs, fmt.Sprintf("wal_checkpoint: %v", err))
	} else {
		log.Println("scheduler: wal_checkpoint(PASSIVE) completed")
	}

	backupDone := false
	if s.backupSvc != nil && s.dataDir != "" {
		backupDir := filepath.Join(s.dataDir, "backups")
		if err := s.backupSvc.WriteAutomatedBackups(ctx, backupDir, 7); err != nil {
			log.Printf("scheduler: automated backup failed: %v", err)
			errMsgs = append(errMsgs, fmt.Sprintf("backup: %v", err))
		} else {
			log.Printf("scheduler: automated backup completed in %s", backupDir)
			backupDone = true
		}
	}

	summary := fmt.Sprintf("purged=%d backup=%t", purged, backupDone)
	if len(errMsgs) > 0 {
		s.recordJob(SchedulerJobMaintenance, start, "error", summary, strings.Join(errMsgs, "; "))
	} else {
		s.recordJob(SchedulerJobMaintenance, start, "ok", summary, "")
	}
}

func (s *Scheduler) runInitialPass(ctx context.Context) {
	s.fetchMissingCovers(ctx)
	s.syncJellyfinMovies(ctx)
	s.refreshMetadata(ctx, "scheduler: starting initial title refresh")
	s.catchUpExtendedCredits(ctx)
	s.CheckAnnualWrapped(ctx)
}

func (s *Scheduler) fetchMissingCovers(ctx context.Context) {
	if s == nil || s.covers == nil {
		return
	}
	mu := s.jobLock(SchedulerJobCoversFetch)
	if !mu.TryLock() {
		log.Printf("scheduler: skipping %s (already running)", SchedulerJobCoversFetch)
		return
	}
	defer mu.Unlock()
	s.fetchMissingCoversUnlocked(ctx)
}

func (s *Scheduler) fetchMissingCoversUnlocked(ctx context.Context) {
	if s == nil || s.covers == nil {
		return
	}
	start := time.Now()
	log.Println("scheduler: fetching missing covers")
	n := s.covers.FetchMissingCovers(ctx)
	if n > 0 {
		log.Printf("scheduler: fetched %d missing covers", n)
	}
	s.recordJob(SchedulerJobCoversFetch, start, "ok", fmt.Sprintf("fetched=%d", n), "")
}

func (s *Scheduler) runScheduledPass(ctx context.Context) {
	s.syncJellyfinMovies(ctx)
	s.refreshMetadata(ctx, "scheduler: starting scheduled title refresh")
	s.catchUpExtendedCredits(ctx)
	s.CheckAnnualWrapped(ctx)

	if s.covers != nil {
		start := time.Now()
		day := time.Now().Weekday()
		log.Printf("scheduler: starting unused covers cleanup for %s", day.String())
		s.covers.CleanupUnusedCovers(ctx, day)
		s.recordJob("covers_cleanup", start, "ok", fmt.Sprintf("day=%s", day.String()), "")
	}

	s.RunMaintenance(ctx)
}

func (s *Scheduler) refreshMetadata(ctx context.Context, logMsg string) {
	if s == nil || s.syncSvc == nil {
		return
	}
	mu := s.jobLock(SchedulerJobMetadataRefresh)
	if !mu.TryLock() {
		log.Printf("scheduler: skipping %s (already running)", SchedulerJobMetadataRefresh)
		return
	}
	defer mu.Unlock()
	s.refreshMetadataUnlocked(ctx, logMsg)
}

func (s *Scheduler) refreshMetadataUnlocked(ctx context.Context, logMsg string) {
	if s == nil || s.syncSvc == nil {
		return
	}
	start := time.Now()
	log.Println(logMsg)
	results := s.syncSvc.RefreshTitles(ctx)
	var errCount int
	var lastErr string
	for _, r := range results {
		if r.Error != nil {
			errCount++
			lastErr = r.Error.Error()
		}
	}
	status := "ok"
	if errCount > 0 && errCount == len(results) {
		status = "error"
	}
	s.recordJob(SchedulerJobMetadataRefresh, start, status, fmt.Sprintf("titles=%d errors=%d", len(results), errCount), lastErr)
}

func (s *Scheduler) catchUpExtendedCredits(ctx context.Context) {
	if s == nil || s.creditsCatchUpper == nil || ctx.Err() != nil {
		return
	}
	mu := s.jobLock(SchedulerJobExtendedCredits)
	if !mu.TryLock() {
		log.Printf("scheduler: skipping %s (already running)", SchedulerJobExtendedCredits)
		return
	}
	defer mu.Unlock()
	s.catchUpExtendedCreditsUnlocked(ctx)
}

func (s *Scheduler) catchUpExtendedCreditsUnlocked(ctx context.Context) {
	if s == nil || s.creditsCatchUpper == nil || ctx.Err() != nil {
		return
	}
	start := time.Now()
	n := s.creditsCatchUpper.CatchUpExtendedCredits(ctx)
	if n > 0 {
		log.Printf("scheduler: caught up extended credits for %d titles", n)
	}
	s.recordJob(SchedulerJobExtendedCredits, start, "ok", fmt.Sprintf("updated=%d", n), "")
}

func (s *Scheduler) syncJellyfinMovies(ctx context.Context) {
	if s == nil || (s.jellyfinMediaSyncer == nil && s.jellyfinSyncer == nil) {
		return
	}
	mu := s.jobLock(SchedulerJobJellyfinUnwatched)
	if !mu.TryLock() {
		log.Printf("scheduler: skipping %s (already running)", SchedulerJobJellyfinUnwatched)
		return
	}
	defer mu.Unlock()
	s.syncJellyfinMoviesUnlocked(ctx)
}

func (s *Scheduler) syncJellyfinMoviesUnlocked(ctx context.Context) {
	if s == nil {
		return
	}
	start := time.Now()
	var (
		summary JellyfinMovieSyncSummary
		err     error
	)
	switch {
	case s.jellyfinMediaSyncer != nil:
		summary, err = s.jellyfinMediaSyncer.SyncUnwatchedMedia(ctx)
	case s.jellyfinSyncer != nil:
		summary, err = s.jellyfinSyncer.SyncUnwatchedMovies(ctx)
	default:
		return
	}
	if err != nil {
		log.Printf("scheduler: jellyfin unwatched sync failed: %v", err)
		s.recordJob(SchedulerJobJellyfinUnwatched, start, "error", "", err.Error())
		return
	}
	if summary.Created > 0 || summary.Errors > 0 {
		log.Printf("scheduler: jellyfin unwatched sync completed (fetched=%d unwatched=%d created=%d skipped=%d errors=%d)",
			summary.Fetched, summary.Unwatched, summary.Created, summary.Skipped, summary.Errors)
	}
	status := "ok"
	if summary.Errors > 0 && summary.Created == 0 && summary.Skipped == 0 {
		status = "error"
	}
	s.recordJob(SchedulerJobJellyfinUnwatched, start, status, fmt.Sprintf("fetched=%d created=%d errors=%d", summary.Fetched, summary.Created, summary.Errors), "")
}

// CheckAnnualWrapped checks if the current year (starting December 15) or the
// immediately elapsed calendar year needs an annual Wrapped snapshot generated.
func (s *Scheduler) CheckAnnualWrapped(ctx context.Context) {
	s.checkAnnualWrappedAt(ctx, time.Now())
}

func (s *Scheduler) checkAnnualWrappedAt(ctx context.Context, now time.Time) {
	if s == nil || s.wrappedRepo == nil || s.statsRepo == nil || s.writeDB == nil {
		return
	}

	years := make([]int, 0, 2)
	if now.Month() == time.December && now.Day() >= 15 && now.Year() >= 2025 {
		years = append(years, now.Year())
	}
	if prev := now.Year() - 1; prev >= 2025 {
		years = append(years, prev)
	}

	for _, targetYear := range years {
		s.ensureWrappedEnqueued(ctx, targetYear)
	}
}

func (s *Scheduler) ensureWrappedEnqueued(ctx context.Context, targetYear int) {
	has, err := s.wrappedRepo.HasSnapshot(ctx, targetYear)
	if err != nil {
		log.Printf("scheduler: check wrapped snapshot for %d: %v", targetYear, err)
		return
	}
	if has {
		return
	}

	// Only enqueue if the target year actually has watch activity
	rawStats, _, err := s.statsRepo.GetWrappedData(ctx, targetYear)
	if err != nil {
		log.Printf("scheduler: check wrapped data for %d: %v", targetYear, err)
		return
	}
	if rawStats.TotalTitles == 0 {
		return
	}

	payload, err := json.Marshal(GenerateWrappedPayload{Year: targetYear})
	if err != nil {
		log.Printf("scheduler: marshal generate_wrapped payload for %d: %v", targetYear, err)
		return
	}

	dedupKey := fmt.Sprintf("generate_wrapped:%d", targetYear)
	if enqErr := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		_, e := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeGenerateWrapped, string(payload), &dedupKey)
		return e
	}); enqErr != nil {
		log.Printf("scheduler: enqueue generate_wrapped for %d: %v", targetYear, enqErr)
	} else {
		log.Printf("scheduler: enqueued generate_wrapped for year %d", targetYear)
	}
}
