package main

// Durable console-side migration history store (%LOCALAPPDATA%\Server Inventory
// Configuration Manager\History\migration-history.json). Tracks per-migration
// wall-clock, active (interval-union), and per-drive cumulative durations,
// bounded chronological sync runs, 4-phase cutover runs, and redacted errors
// across every migration engine.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	mhSchemaVersion        = 1
	mhMaxMigrations        = 200
	mhMaxSyncsPerMigration = 500
	mhMaxCutoversPerMig    = 20
	mhMaxErrorsPerSync     = 50
	mhMaxFailedSamples     = 20
	mhMaxTextLen           = 400
	mhMaxKeptCutoverSyncs  = 50
	mhMaxKeptErrorSyncs    = 100
)

// Canonical 4 cutover phase IDs and titles matching the operator request and
// PROJECT.md interface contract.
const (
	mhPhaseFinalCopySource = "final_copy_source"
	mhPhaseTurnOffSource   = "turn_off_source"
	mhPhaseFinalCopyDest   = "final_copy_destination"
	mhPhaseRebootDest      = "reboot_destination"

	mhTitleFinalCopySource = "Final copy from source"
	mhTitleTurnOffSource   = "Turn off source"
	mhTitleFinalCopyDest   = "Final copy to destination"
	mhTitleRebootDest      = "Reboot into production on destination"
)

type mhFile struct {
	Version    int           `json:"version"`
	UpdatedAt  time.Time     `json:"updatedAt"`
	Backfilled bool          `json:"backfilled,omitempty"`
	Migrations []mhMigration `json:"migrations"`
}

type mhMigration struct {
	ID                    string           `json:"id"`
	Kind                  string           `json:"kind"`
	Name                  string           `json:"name"`
	Source                string           `json:"source"`
	Target                string           `json:"target,omitempty"`
	PlanID                string           `json:"planId,omitempty"`
	PlanName              string           `json:"planName,omitempty"`
	AgentID               string           `json:"agentId,omitempty"`
	JobID                 string           `json:"jobId,omitempty"`
	VMID                  string           `json:"vmId,omitempty"`
	Method                string           `json:"method,omitempty"`
	State                 string           `json:"state,omitempty"`
	Backfilled            bool             `json:"backfilled,omitempty"`
	CreatedAt             time.Time        `json:"createdAt,omitempty"`
	FirstSyncAt           time.Time        `json:"firstSyncAt,omitempty"`
	LastSyncAt            time.Time        `json:"lastSyncAt,omitempty"`
	CompletedAt           time.Time        `json:"completedAt,omitempty"`
	UpdatedAt             time.Time        `json:"updatedAt,omitempty"`
	TotalWallSeconds      float64          `json:"totalWallSeconds"`
	TotalActiveSeconds    float64          `json:"totalActiveSeconds"`
	TotalDriveSeconds     float64          `json:"totalDriveSeconds"`
	TotalBytesRead        int64            `json:"totalBytesRead"`
	TotalBytesTransferred int64            `json:"totalBytesTransferred"`
	SyncCount             int              `json:"syncCount"`
	FailedSyncCount       int              `json:"failedSyncCount"`
	ErrorCount            int              `json:"errorCount"`
	Drives                []mhDriveSummary `json:"drives"`
	Syncs                 []mhSyncRun      `json:"syncs"`
	Cutovers              []mhCutoverRun   `json:"cutovers"`
	AppReady              []mhAppReady     `json:"appReady,omitempty"`

	// Pruned-carry accumulators ensure bounded retention never shrinks totals.
	PrunedSyncCount        int       `json:"prunedSyncCount,omitempty"`
	PrunedFailedSyncCount  int       `json:"prunedFailedSyncCount,omitempty"`
	PrunedErrorCount       int       `json:"prunedErrorCount,omitempty"`
	PrunedActiveSeconds    float64   `json:"prunedActiveSeconds,omitempty"`
	PrunedDriveSeconds     float64   `json:"prunedDriveSeconds,omitempty"`
	PrunedBytesRead        int64     `json:"prunedBytesRead,omitempty"`
	PrunedBytesTransferred int64     `json:"prunedBytesTransferred,omitempty"`
	PrunedEarliestAt       time.Time `json:"prunedEarliestAt,omitempty"`
	PrunedLatestAt         time.Time `json:"prunedLatestAt,omitempty"`
	NextSeq                int       `json:"nextSeq,omitempty"`
}

type mhDriveSummary struct {
	Key                string    `json:"key"`
	Label              string    `json:"label,omitempty"`
	Kind               string    `json:"kind,omitempty"`
	Method             string    `json:"method,omitempty"`
	Dest               string    `json:"dest,omitempty"`
	SourceBytes        int64     `json:"sourceBytes,omitempty"`
	UsedBytes          int64     `json:"usedBytes,omitempty"`
	ShadowStorageBytes int64     `json:"shadowStorageBytes,omitempty"`
	SyncCount          int       `json:"syncCount"`
	DeltaCount         int       `json:"deltaCount"`
	FailedCount        int       `json:"failedCount"`
	ErrorCount         int       `json:"errorCount"`
	TotalSeconds       float64   `json:"totalSeconds"`
	InitialSeconds     float64   `json:"initialSeconds"`
	LastSeconds        float64   `json:"lastSeconds"`
	MedianDeltaSeconds float64   `json:"medianDeltaSeconds"`
	MedianRateBps      float64   `json:"medianRateBps"`
	LastSyncAt         time.Time `json:"lastSyncAt,omitempty"`
	LastOKAt           time.Time `json:"lastOkAt,omitempty"`
	LastError          string    `json:"lastError,omitempty"`

	// Pruned-carry accumulators so per-drive cumulative totals never shrink.
	PrunedSyncCount    int       `json:"prunedSyncCount,omitempty"`
	PrunedDeltaCount   int       `json:"prunedDeltaCount,omitempty"`
	PrunedFailedCount  int       `json:"prunedFailedCount,omitempty"`
	PrunedErrorCount   int       `json:"prunedErrorCount,omitempty"`
	PrunedTotalSeconds float64   `json:"prunedTotalSeconds,omitempty"`
	PrunedInitialSec   float64   `json:"prunedInitialSeconds,omitempty"`
	PrunedLastSyncAt   time.Time `json:"prunedLastSyncAt,omitempty"`
	PrunedLastOKAt     time.Time `json:"prunedLastOkAt,omitempty"`
}

type mhSyncRun struct {
	ID               string        `json:"id"`
	DedupeKey        string        `json:"dedupeKey,omitempty"`
	Seq              int           `json:"seq"`
	Round            int           `json:"round,omitempty"`
	Kind             string        `json:"kind"`              // initial, sync, cutover
	Trigger          string        `json:"trigger,omitempty"` // manual, scheduled, cutover, backfill
	StartedAt        time.Time     `json:"startedAt,omitempty"`
	FinishedAt       time.Time     `json:"finishedAt,omitempty"`
	DurationSeconds  float64       `json:"durationSeconds"`
	Status           string        `json:"status"` // ok, done, warning, failed, stopped, canceled
	BytesRead        int64         `json:"bytesRead"`
	BytesTransferred int64         `json:"bytesTransferred"`
	FilesTotal       int64         `json:"filesTotal,omitempty"`
	FilesCopied      int64         `json:"filesCopied,omitempty"`
	FilesFailed      int64         `json:"filesFailed,omitempty"`
	Backfilled       bool          `json:"backfilled,omitempty"`
	Drives           []mhDriveSync `json:"drives"`
	Errors           []mhError     `json:"errors"`
}

type mhDriveSync struct {
	Key              string    `json:"key"`
	Label            string    `json:"label,omitempty"`
	Kind             string    `json:"kind,omitempty"`
	Method           string    `json:"method,omitempty"`
	Dest             string    `json:"dest,omitempty"`
	StartedAt        time.Time `json:"startedAt,omitempty"`
	FinishedAt       time.Time `json:"finishedAt,omitempty"`
	DurationSeconds  float64   `json:"durationSeconds"`
	CopySeconds      float64   `json:"copySeconds"`
	ShadowSeconds    float64   `json:"shadowSeconds"`
	VerifySeconds    float64   `json:"verifySeconds"`
	LinksSeconds     float64   `json:"linksSeconds"`
	BytesTotal       int64     `json:"bytesTotal"`
	BytesRead        int64     `json:"bytesRead"`
	BytesTransferred int64     `json:"bytesTransferred"`
	ShadowBytes      int64     `json:"shadowBytes"`
	UsedBytes        int64     `json:"usedBytes,omitempty"`
	ShadowStorage    int64     `json:"shadowStorageBytes,omitempty"`
	FilesTotal       int64     `json:"filesTotal"`
	FilesCopied      int64     `json:"filesCopied"`
	FilesSkipped     int64     `json:"filesSkipped"`
	FilesFailed      int64     `json:"filesFailed"`
	RateBps          float64   `json:"rateBps"`
	Status           string    `json:"status"`
	Error            string    `json:"error,omitempty"`
	Note             string    `json:"note,omitempty"`
}

type mhCutoverRun struct {
	ID              string           `json:"id"`
	DedupeKey       string           `json:"dedupeKey,omitempty"`
	StartedAt       time.Time        `json:"startedAt,omitempty"`
	FinishedAt      time.Time        `json:"finishedAt,omitempty"`
	DurationSeconds float64          `json:"durationSeconds"`
	Status          string           `json:"status"` // running, done, failed, canceled, blocked
	Mode            string           `json:"mode,omitempty"`
	Backfilled      bool             `json:"backfilled,omitempty"`
	Phases          []mhCutoverPhase `json:"phases"`
	Errors          []mhError        `json:"errors"`
}

type mhCutoverPhase struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	EngineStep      string    `json:"engineStep,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds"`
	Status          string    `json:"status"` // pending, running, done, failed, skipped
	Detail          string    `json:"detail,omitempty"`
}

type mhError struct {
	At          time.Time `json:"at,omitempty"`
	Scope       string    `json:"scope,omitempty"`
	Drive       string    `json:"drive,omitempty"`
	Code        string    `json:"code,omitempty"`
	Message     string    `json:"message"`
	Detail      string    `json:"detail,omitempty"`
	FilesCount  int64     `json:"filesCount,omitempty"`
	SampleFiles []string  `json:"sampleFiles,omitempty"`
}

func mhOptTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func (f mhFile) MarshalJSON() ([]byte, error) {
	type wire struct {
		Version    int           `json:"version"`
		UpdatedAt  *time.Time    `json:"updatedAt,omitempty"`
		Backfilled bool          `json:"backfilled,omitempty"`
		Migrations []mhMigration `json:"migrations"`
	}
	migs := f.Migrations
	if migs == nil {
		migs = []mhMigration{}
	}
	return json.Marshal(wire{
		Version:    f.Version,
		UpdatedAt:  mhOptTime(f.UpdatedAt),
		Backfilled: f.Backfilled,
		Migrations: migs,
	})
}

func (m mhMigration) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID                    string           `json:"id"`
		Kind                  string           `json:"kind"`
		Name                  string           `json:"name"`
		Source                string           `json:"source"`
		Target                string           `json:"target,omitempty"`
		PlanID                string           `json:"planId,omitempty"`
		PlanName              string           `json:"planName,omitempty"`
		AgentID               string           `json:"agentId,omitempty"`
		JobID                 string           `json:"jobId,omitempty"`
		VMID                  string           `json:"vmId,omitempty"`
		Method                string           `json:"method,omitempty"`
		State                 string           `json:"state,omitempty"`
		Backfilled            bool             `json:"backfilled,omitempty"`
		CreatedAt             *time.Time       `json:"createdAt,omitempty"`
		FirstSyncAt           *time.Time       `json:"firstSyncAt,omitempty"`
		LastSyncAt            *time.Time       `json:"lastSyncAt,omitempty"`
		CompletedAt           *time.Time       `json:"completedAt,omitempty"`
		UpdatedAt             *time.Time       `json:"updatedAt,omitempty"`
		TotalWallSeconds      float64          `json:"totalWallSeconds"`
		TotalActiveSeconds    float64          `json:"totalActiveSeconds"`
		TotalDriveSeconds     float64          `json:"totalDriveSeconds"`
		TotalBytesRead        int64            `json:"totalBytesRead"`
		TotalBytesTransferred int64            `json:"totalBytesTransferred"`
		SyncCount             int              `json:"syncCount"`
		FailedSyncCount       int              `json:"failedSyncCount"`
		ErrorCount            int              `json:"errorCount"`
		Drives                []mhDriveSummary `json:"drives"`
		Syncs                 []mhSyncRun      `json:"syncs"`
		Cutovers              []mhCutoverRun   `json:"cutovers"`

		PrunedSyncCount        int        `json:"prunedSyncCount,omitempty"`
		PrunedFailedSyncCount  int        `json:"prunedFailedSyncCount,omitempty"`
		PrunedErrorCount       int        `json:"prunedErrorCount,omitempty"`
		PrunedActiveSeconds    float64    `json:"prunedActiveSeconds,omitempty"`
		PrunedDriveSeconds     float64    `json:"prunedDriveSeconds,omitempty"`
		PrunedBytesRead        int64      `json:"prunedBytesRead,omitempty"`
		PrunedBytesTransferred int64      `json:"prunedBytesTransferred,omitempty"`
		PrunedEarliestAt       *time.Time `json:"prunedEarliestAt,omitempty"`
		PrunedLatestAt         *time.Time `json:"prunedLatestAt,omitempty"`
		NextSeq                int        `json:"nextSeq,omitempty"`
	}
	drives := m.Drives
	if drives == nil {
		drives = []mhDriveSummary{}
	}
	syncs := m.Syncs
	if syncs == nil {
		syncs = []mhSyncRun{}
	}
	cutovers := m.Cutovers
	if cutovers == nil {
		cutovers = []mhCutoverRun{}
	}
	return json.Marshal(wire{
		ID:                     m.ID,
		Kind:                   m.Kind,
		Name:                   m.Name,
		Source:                 m.Source,
		Target:                 m.Target,
		PlanID:                 m.PlanID,
		PlanName:               m.PlanName,
		AgentID:                m.AgentID,
		JobID:                  m.JobID,
		VMID:                   m.VMID,
		Method:                 m.Method,
		State:                  m.State,
		Backfilled:             m.Backfilled,
		CreatedAt:              mhOptTime(m.CreatedAt),
		FirstSyncAt:            mhOptTime(m.FirstSyncAt),
		LastSyncAt:             mhOptTime(m.LastSyncAt),
		CompletedAt:            mhOptTime(m.CompletedAt),
		UpdatedAt:              mhOptTime(m.UpdatedAt),
		TotalWallSeconds:       m.TotalWallSeconds,
		TotalActiveSeconds:     m.TotalActiveSeconds,
		TotalDriveSeconds:      m.TotalDriveSeconds,
		TotalBytesRead:         m.TotalBytesRead,
		TotalBytesTransferred:  m.TotalBytesTransferred,
		SyncCount:              m.SyncCount,
		FailedSyncCount:        m.FailedSyncCount,
		ErrorCount:             m.ErrorCount,
		Drives:                 drives,
		Syncs:                  syncs,
		Cutovers:               cutovers,
		PrunedSyncCount:        m.PrunedSyncCount,
		PrunedFailedSyncCount:  m.PrunedFailedSyncCount,
		PrunedErrorCount:       m.PrunedErrorCount,
		PrunedActiveSeconds:    m.PrunedActiveSeconds,
		PrunedDriveSeconds:     m.PrunedDriveSeconds,
		PrunedBytesRead:        m.PrunedBytesRead,
		PrunedBytesTransferred: m.PrunedBytesTransferred,
		PrunedEarliestAt:       mhOptTime(m.PrunedEarliestAt),
		PrunedLatestAt:         mhOptTime(m.PrunedLatestAt),
		NextSeq:                m.NextSeq,
	})
}

func (d mhDriveSummary) MarshalJSON() ([]byte, error) {
	type wire struct {
		Key                string     `json:"key"`
		Label              string     `json:"label,omitempty"`
		Kind               string     `json:"kind,omitempty"`
		Method             string     `json:"method,omitempty"`
		Dest               string     `json:"dest,omitempty"`
		SourceBytes        int64      `json:"sourceBytes,omitempty"`
		UsedBytes          int64      `json:"usedBytes,omitempty"`
		ShadowStorageBytes int64      `json:"shadowStorageBytes,omitempty"`
		SyncCount          int        `json:"syncCount"`
		DeltaCount         int        `json:"deltaCount"`
		FailedCount        int        `json:"failedCount"`
		ErrorCount         int        `json:"errorCount"`
		TotalSeconds       float64    `json:"totalSeconds"`
		InitialSeconds     float64    `json:"initialSeconds"`
		LastSeconds        float64    `json:"lastSeconds"`
		MedianDeltaSeconds float64    `json:"medianDeltaSeconds"`
		MedianRateBps      float64    `json:"medianRateBps"`
		LastSyncAt         *time.Time `json:"lastSyncAt,omitempty"`
		LastOKAt           *time.Time `json:"lastOkAt,omitempty"`
		LastError          string     `json:"lastError,omitempty"`

		PrunedSyncCount    int        `json:"prunedSyncCount,omitempty"`
		PrunedDeltaCount   int        `json:"prunedDeltaCount,omitempty"`
		PrunedFailedCount  int        `json:"prunedFailedCount,omitempty"`
		PrunedErrorCount   int        `json:"prunedErrorCount,omitempty"`
		PrunedTotalSeconds float64    `json:"prunedTotalSeconds,omitempty"`
		PrunedInitialSec   float64    `json:"prunedInitialSeconds,omitempty"`
		PrunedLastSyncAt   *time.Time `json:"prunedLastSyncAt,omitempty"`
		PrunedLastOKAt     *time.Time `json:"prunedLastOkAt,omitempty"`
	}
	return json.Marshal(wire{
		Key:                d.Key,
		Label:              d.Label,
		Kind:               d.Kind,
		Method:             d.Method,
		Dest:               d.Dest,
		SourceBytes:        d.SourceBytes,
		UsedBytes:          d.UsedBytes,
		ShadowStorageBytes: d.ShadowStorageBytes,
		SyncCount:          d.SyncCount,
		DeltaCount:         d.DeltaCount,
		FailedCount:        d.FailedCount,
		ErrorCount:         d.ErrorCount,
		TotalSeconds:       d.TotalSeconds,
		InitialSeconds:     d.InitialSeconds,
		LastSeconds:        d.LastSeconds,
		MedianDeltaSeconds: d.MedianDeltaSeconds,
		MedianRateBps:      d.MedianRateBps,
		LastSyncAt:         mhOptTime(d.LastSyncAt),
		LastOKAt:           mhOptTime(d.LastOKAt),
		LastError:          d.LastError,
		PrunedSyncCount:    d.PrunedSyncCount,
		PrunedDeltaCount:   d.PrunedDeltaCount,
		PrunedFailedCount:  d.PrunedFailedCount,
		PrunedErrorCount:   d.PrunedErrorCount,
		PrunedTotalSeconds: d.PrunedTotalSeconds,
		PrunedInitialSec:   d.PrunedInitialSec,
		PrunedLastSyncAt:   mhOptTime(d.PrunedLastSyncAt),
		PrunedLastOKAt:     mhOptTime(d.PrunedLastOKAt),
	})
}

func (s mhSyncRun) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID               string        `json:"id"`
		DedupeKey        string        `json:"dedupeKey,omitempty"`
		Seq              int           `json:"seq"`
		Round            int           `json:"round,omitempty"`
		Kind             string        `json:"kind"`
		Trigger          string        `json:"trigger,omitempty"`
		StartedAt        *time.Time    `json:"startedAt,omitempty"`
		FinishedAt       *time.Time    `json:"finishedAt,omitempty"`
		DurationSeconds  float64       `json:"durationSeconds"`
		Status           string        `json:"status"`
		BytesRead        int64         `json:"bytesRead"`
		BytesTransferred int64         `json:"bytesTransferred"`
		FilesTotal       int64         `json:"filesTotal,omitempty"`
		FilesCopied      int64         `json:"filesCopied,omitempty"`
		FilesFailed      int64         `json:"filesFailed,omitempty"`
		Backfilled       bool          `json:"backfilled,omitempty"`
		Drives           []mhDriveSync `json:"drives"`
		Errors           []mhError     `json:"errors"`
	}
	drives := s.Drives
	if drives == nil {
		drives = []mhDriveSync{}
	}
	errs := s.Errors
	if errs == nil {
		errs = []mhError{}
	}
	return json.Marshal(wire{
		ID:               s.ID,
		DedupeKey:        s.DedupeKey,
		Seq:              s.Seq,
		Round:            s.Round,
		Kind:             s.Kind,
		Trigger:          s.Trigger,
		StartedAt:        mhOptTime(s.StartedAt),
		FinishedAt:       mhOptTime(s.FinishedAt),
		DurationSeconds:  s.DurationSeconds,
		Status:           s.Status,
		BytesRead:        s.BytesRead,
		BytesTransferred: s.BytesTransferred,
		FilesTotal:       s.FilesTotal,
		FilesCopied:      s.FilesCopied,
		FilesFailed:      s.FilesFailed,
		Backfilled:       s.Backfilled,
		Drives:           drives,
		Errors:           errs,
	})
}

func (d mhDriveSync) MarshalJSON() ([]byte, error) {
	type wire struct {
		Key              string     `json:"key"`
		Label            string     `json:"label,omitempty"`
		Kind             string     `json:"kind,omitempty"`
		Method           string     `json:"method,omitempty"`
		Dest             string     `json:"dest,omitempty"`
		StartedAt        *time.Time `json:"startedAt,omitempty"`
		FinishedAt       *time.Time `json:"finishedAt,omitempty"`
		DurationSeconds  float64    `json:"durationSeconds"`
		CopySeconds      float64    `json:"copySeconds"`
		ShadowSeconds    float64    `json:"shadowSeconds"`
		VerifySeconds    float64    `json:"verifySeconds"`
		LinksSeconds     float64    `json:"linksSeconds"`
		BytesTotal       int64      `json:"bytesTotal"`
		BytesRead        int64      `json:"bytesRead"`
		BytesTransferred int64      `json:"bytesTransferred"`
		ShadowBytes      int64      `json:"shadowBytes"`
		UsedBytes        int64      `json:"usedBytes,omitempty"`
		ShadowStorage    int64      `json:"shadowStorageBytes,omitempty"`
		FilesTotal       int64      `json:"filesTotal"`
		FilesCopied      int64      `json:"filesCopied"`
		FilesSkipped     int64      `json:"filesSkipped"`
		FilesFailed      int64      `json:"filesFailed"`
		RateBps          float64    `json:"rateBps"`
		Status           string     `json:"status"`
		Error            string     `json:"error,omitempty"`
		Note             string     `json:"note,omitempty"`
	}
	return json.Marshal(wire{
		Key:              d.Key,
		Label:            d.Label,
		Kind:             d.Kind,
		Method:           d.Method,
		Dest:             d.Dest,
		StartedAt:        mhOptTime(d.StartedAt),
		FinishedAt:       mhOptTime(d.FinishedAt),
		DurationSeconds:  d.DurationSeconds,
		CopySeconds:      d.CopySeconds,
		ShadowSeconds:    d.ShadowSeconds,
		VerifySeconds:    d.VerifySeconds,
		LinksSeconds:     d.LinksSeconds,
		BytesTotal:       d.BytesTotal,
		BytesRead:        d.BytesRead,
		BytesTransferred: d.BytesTransferred,
		ShadowBytes:      d.ShadowBytes,
		UsedBytes:        d.UsedBytes,
		ShadowStorage:    d.ShadowStorage,
		FilesTotal:       d.FilesTotal,
		FilesCopied:      d.FilesCopied,
		FilesSkipped:     d.FilesSkipped,
		FilesFailed:      d.FilesFailed,
		RateBps:          d.RateBps,
		Status:           d.Status,
		Error:            d.Error,
		Note:             d.Note,
	})
}

func (c mhCutoverRun) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID              string           `json:"id"`
		DedupeKey       string           `json:"dedupeKey,omitempty"`
		StartedAt       *time.Time       `json:"startedAt,omitempty"`
		FinishedAt      *time.Time       `json:"finishedAt,omitempty"`
		DurationSeconds float64          `json:"durationSeconds"`
		Status          string           `json:"status"`
		Mode            string           `json:"mode,omitempty"`
		Backfilled      bool             `json:"backfilled,omitempty"`
		Phases          []mhCutoverPhase `json:"phases"`
		Errors          []mhError        `json:"errors"`
	}
	phases := c.Phases
	if phases == nil {
		phases = []mhCutoverPhase{}
	}
	errs := c.Errors
	if errs == nil {
		errs = []mhError{}
	}
	return json.Marshal(wire{
		ID:              c.ID,
		DedupeKey:       c.DedupeKey,
		StartedAt:       mhOptTime(c.StartedAt),
		FinishedAt:      mhOptTime(c.FinishedAt),
		DurationSeconds: c.DurationSeconds,
		Status:          c.Status,
		Mode:            c.Mode,
		Backfilled:      c.Backfilled,
		Phases:          phases,
		Errors:          errs,
	})
}

func (p mhCutoverPhase) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID              string     `json:"id"`
		Title           string     `json:"title"`
		EngineStep      string     `json:"engineStep,omitempty"`
		StartedAt       *time.Time `json:"startedAt,omitempty"`
		FinishedAt      *time.Time `json:"finishedAt,omitempty"`
		DurationSeconds float64    `json:"durationSeconds"`
		Status          string     `json:"status"`
		Detail          string     `json:"detail,omitempty"`
	}
	return json.Marshal(wire{
		ID:              p.ID,
		Title:           p.Title,
		EngineStep:      p.EngineStep,
		StartedAt:       mhOptTime(p.StartedAt),
		FinishedAt:      mhOptTime(p.FinishedAt),
		DurationSeconds: p.DurationSeconds,
		Status:          p.Status,
		Detail:          p.Detail,
	})
}

func (e mhError) MarshalJSON() ([]byte, error) {
	type wire struct {
		At          *time.Time `json:"at,omitempty"`
		Scope       string     `json:"scope,omitempty"`
		Drive       string     `json:"drive,omitempty"`
		Code        string     `json:"code,omitempty"`
		Message     string     `json:"message"`
		Detail      string     `json:"detail,omitempty"`
		FilesCount  int64      `json:"filesCount,omitempty"`
		SampleFiles []string   `json:"sampleFiles,omitempty"`
	}
	return json.Marshal(wire{
		At:          mhOptTime(e.At),
		Scope:       e.Scope,
		Drive:       e.Drive,
		Code:        e.Code,
		Message:     e.Message,
		Detail:      e.Detail,
		FilesCount:  e.FilesCount,
		SampleFiles: e.SampleFiles,
	})
}

type mhSummary struct {
	TotalMigrations       int     `json:"totalMigrations"`
	Active                int     `json:"active"`
	Completed             int     `json:"completed"`
	Failed                int     `json:"failed"`
	TotalSyncs            int     `json:"totalSyncs"`
	TotalErrors           int     `json:"totalErrors"`
	MigrationsWithErrors  int     `json:"migrationsWithErrors"`
	TotalActiveSeconds    float64 `json:"totalActiveSeconds"`
	TotalWallSeconds      float64 `json:"totalWallSeconds"`
	TotalDriveSeconds     float64 `json:"totalDriveSeconds"`
	TotalBytesTransferred int64   `json:"totalBytesTransferred"`
}

// mhMigrationMeta carries identity and descriptive metadata passed by engine
// hooks or backfill readers when creating or updating a migration record.
type mhMigrationMeta struct {
	ID          string
	Kind        string
	Name        string
	Source      string
	Target      string
	PlanID      string
	PlanName    string
	AgentID     string
	JobID       string
	VMID        string
	Method      string
	State       string
	Backfilled  bool
	CreatedAt   time.Time
	CompletedAt time.Time
}

// mhStore persists migration history under <baseDir>/History/migration-history.json.
// Lock discipline: strict single-direction ordering s.saveMu -> s.mu.
// s.mu is a strict leaf lock (never performs disk I/O and never calls back into
// any engine mutex).
type mhStore struct {
	baseDir string
	path    string
	now     func() time.Time

	saveMu sync.Mutex // serializes disk reads/backfill and vmReplaceRecord writes
	mu     sync.Mutex // guards loaded and file
	loaded bool
	file   mhFile
}

var (
	mhStoresMu sync.Mutex
	mhStores   = map[string]*mhStore{}
)

// mhStoreForDir returns the process-wide history store for baseDir
// (%LOCALAPPDATA%\Server Inventory Configuration Manager), or nil when empty.
func mhStoreForDir(baseDir string) *mhStore {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return nil
	}
	clean := filepath.Clean(trimmed)
	mhStoresMu.Lock()
	defer mhStoresMu.Unlock()
	if s, ok := mhStores[clean]; ok {
		return s
	}
	s := newMHStore(clean)
	mhStores[clean] = s
	return s
}

// newMHStore builds an isolated store for baseDir without doing disk I/O yet.
func newMHStore(baseDir string) *mhStore {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return nil
	}
	clean := filepath.Clean(trimmed)
	return &mhStore{
		baseDir: clean,
		path:    filepath.Join(clean, "History", "migration-history.json"),
		now:     func() time.Time { return time.Now().UTC() },
		file:    mhFile{Version: mhSchemaVersion, Migrations: []mhMigration{}},
	}
}

func (s *mhStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *mhStore) nowUTC() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// ensureLoaded performs lazy one-time load (and read-only backfill when the
// history file does not yet exist) without holding s.mu during disk I/O.
func (s *mhStore) ensureLoaded() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.loaded {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	if s.loaded {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	loadedFile, needSave := s.loadOrBackfillFromDisk()
	if needSave {
		_ = s.writeSnapshotLocked(loadedFile)
	}

	s.mu.Lock()
	s.file = loadedFile
	s.loaded = true
	s.mu.Unlock()
}

// loadOrBackfillFromDisk runs under s.saveMu (never holding s.mu).
func (s *mhStore) loadOrBackfillFromDisk() (mhFile, bool) {
	raw, err := vmReadRecordFile(s.path)
	if err == nil {
		var parsed mhFile
		if json.Unmarshal(raw, &parsed) == nil && parsed.Version > 0 {
			parsed.Version = mhSchemaVersion
			if parsed.Migrations == nil {
				parsed.Migrations = []mhMigration{}
			}
			for i := range parsed.Migrations {
				mhNormalizeMigration(&parsed.Migrations[i])
			}
			mhPruneMigrations(&parsed)
			return parsed, false
		}
		// Corrupt JSON on disk: recover gracefully with fresh schema without panicking.
		return mhFile{Version: mhSchemaVersion, UpdatedAt: s.nowUTC(), Migrations: []mhMigration{}}, false
	}
	if !os.IsNotExist(err) {
		return mhFile{Version: mhSchemaVersion, UpdatedAt: s.nowUTC(), Migrations: []mhMigration{}}, false
	}
	// History file does not yet exist: run one-time read-only backfill.
	f := mhFile{Version: mhSchemaVersion, UpdatedAt: s.nowUTC(), Backfilled: true, Migrations: []mhMigration{}}
	changed := mhBackfillDirIntoFile(s.baseDir, &f, s.nowUTC())
	if changed {
		f.UpdatedAt = s.nowUTC()
	}
	return f, changed
}

// persist writes the latest in-memory snapshot to disk under s.saveMu.
func (s *mhStore) persist() error {
	if s == nil {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	snap := mhCloneFile(s.file)
	s.mu.Unlock()

	return s.writeSnapshotLocked(snap)
}

// writeSnapshotLocked writes snap atomically to s.path. Caller holds s.saveMu.
func (s *mhStore) writeSnapshotLocked(snap mhFile) error {
	if s == nil || s.path == "" {
		return nil
	}
	if snap.Version == 0 {
		snap.Version = mhSchemaVersion
	}
	if snap.Migrations == nil {
		snap.Migrations = []mhMigration{}
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	vmRemoveStaleRecordTemps(s.path)
	return vmReplaceRecord(s.path, raw)
}

// Backfill runs read-only backfill from s.baseDir and merges any missing records
// idempotently into the store, persisting only if new data was added.
func (s *mhStore) Backfill() error {
	if s == nil {
		return nil
	}
	s.ensureLoaded()

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	// Perform all backfill disk reads into a temporary file outside s.mu.
	tmp := mhFile{Version: mhSchemaVersion, Migrations: []mhMigration{}}
	if !mhBackfillDirIntoFile(s.baseDir, &tmp, s.nowUTC()) {
		return nil
	}

	s.mu.Lock()
	changed := false
	for _, m := range tmp.Migrations {
		meta := mhMetaFromMigration(m)
		for _, d := range m.Drives {
			if mhUpsertDriveMeta(&s.file, meta, d, s.nowUTC()) {
				changed = true
			}
		}
		for _, run := range m.Syncs {
			if mhRecordSyncInFile(&s.file, meta, run, s.nowUTC()) {
				changed = true
			}
		}
		for _, cut := range m.Cutovers {
			if mhRecordCutoverInFile(&s.file, meta, cut, s.nowUTC()) {
				changed = true
			}
		}
	}
	if changed {
		s.file.Backfilled = true
		s.file.UpdatedAt = s.nowUTC()
	}
	snap := mhCloneFile(s.file)
	s.mu.Unlock()

	if !changed {
		return nil
	}
	return s.writeSnapshotLocked(snap)
}

// List returns deep-cloned migrations sorted newest-updated first.
func (s *mhStore) List() []mhMigration {
	if s == nil {
		return []mhMigration{}
	}
	s.ensureLoaded()
	s.mu.Lock()
	out := make([]mhMigration, len(s.file.Migrations))
	for i := range s.file.Migrations {
		out[i] = mhCloneMigration(s.file.Migrations[i])
	}
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		ti := mhMigrationSortTime(out[i])
		tj := mhMigrationSortTime(out[j])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a deep-cloned migration matching exact key (or normalized lookup).
func (s *mhStore) Get(key string) (*mhMigration, bool) {
	if s == nil || strings.TrimSpace(key) == "" {
		return nil, false
	}
	return s.Find(key, "", "", "", "", "")
}

// Find resolves a migration by exact key, agent+job, plan+vm, re-paired job ID,
// or server name via ffSameServer (always guarding non-empty inputs).
func (s *mhStore) Find(key, agent, job, planID, vmID, source string) (*mhMigration, bool) {
	if s == nil {
		return nil, false
	}
	s.ensureLoaded()
	s.mu.Lock()
	idx := mhFindMigrationIndex(s.file.Migrations, key, agent, job, planID, vmID, source)
	if idx < 0 {
		s.mu.Unlock()
		return nil, false
	}
	cloned := mhCloneMigration(s.file.Migrations[idx])
	s.mu.Unlock()
	return &cloned, true
}

// Summary returns aggregate KPI totals across all tracked migrations.
func (s *mhStore) Summary() mhSummary {
	if s == nil {
		return mhSummary{}
	}
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	return mhSummarizeMigrations(s.file.Migrations)
}

// UpsertMigration creates or updates migration metadata without recording a sync.
func (s *mhStore) UpsertMigration(meta mhMigrationMeta) error {
	if s == nil {
		return nil
	}
	s.ensureLoaded()
	s.mu.Lock()
	changed := mhUpsertMigrationMeta(&s.file, meta, s.nowUTC())
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.persist()
}

// RecordSync records (or idempotently deduplicates) one sync run.
// When dedupeKey matches an unchanged entry and metadata is unchanged, it
// returns nil immediately without touching disk.
func (s *mhStore) RecordSync(meta mhMigrationMeta, run mhSyncRun) error {
	if s == nil {
		return nil
	}
	s.ensureLoaded()
	s.mu.Lock()
	changed := mhRecordSyncInFile(&s.file, meta, run, s.nowUTC())
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.persist()
}

// RecordSyncDrive upserts a single finished drive into a shared batch sync run
// identified by batchDedupeKey, immediately persisting completed drives even
// while sibling drives in the same parallel batch continue running.
func (s *mhStore) RecordSyncDrive(meta mhMigrationMeta, batchDedupeKey, kind, trigger string, drive mhDriveSync, errs []mhError) error {
	if s == nil {
		return nil
	}
	s.ensureLoaded()
	s.mu.Lock()
	changed := mhRecordSyncDriveInFile(&s.file, meta, batchDedupeKey, kind, trigger, drive, errs, s.nowUTC())
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.persist()
}

// RecordCutover records (or updates in place by dedupeKey) one cutover run.
func (s *mhStore) RecordCutover(meta mhMigrationMeta, cut mhCutoverRun) error {
	if s == nil {
		return nil
	}
	s.ensureLoaded()
	s.mu.Lock()
	changed := mhRecordCutoverInFile(&s.file, meta, cut, s.nowUTC())
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.persist()
}

// mhSummarizeMigrations computes top-level KPI rollups across a list of migrations.
func mhSummarizeMigrations(migrations []mhMigration) mhSummary {
	var sum mhSummary
	sum.TotalMigrations = len(migrations)
	for _, m := range migrations {
		switch m.State {
		case "completed":
			sum.Completed++
		case "failed":
			sum.Failed++
		default:
			sum.Active++
		}
		sum.TotalSyncs += m.SyncCount
		sum.TotalErrors += m.ErrorCount
		// The same test as the page's "Only with errors" filter, so the tile and the list agree.
		if m.ErrorCount > 0 || m.FailedSyncCount > 0 {
			sum.MigrationsWithErrors++
		}
		sum.TotalActiveSeconds += m.TotalActiveSeconds
		sum.TotalWallSeconds += m.TotalWallSeconds
		sum.TotalDriveSeconds += m.TotalDriveSeconds
		sum.TotalBytesTransferred += m.TotalBytesTransferred
	}
	return sum
}

// mhFindMigrationIndex resolves a migration index using canonical keys,
// agent+job, plan+vm, re-paired job ID suffix, or ffSameServer source match.
func mhFindMigrationIndex(migrations []mhMigration, key, agent, job, planID, vmID, source string) int {
	key = strings.TrimSpace(key)
	agent = strings.TrimSpace(agent)
	job = strings.TrimSpace(job)
	planID = strings.TrimSpace(planID)
	vmID = strings.TrimSpace(vmID)
	source = strings.TrimSpace(source)

	// Extract structured components if key encodes them.
	if key != "" {
		if strings.HasPrefix(key, "job:") {
			rest := strings.TrimPrefix(key, "job:")
			if sep := strings.Index(rest, "|"); sep > 0 {
				if agent == "" {
					agent = rest[:sep]
				}
				if job == "" {
					job = rest[sep+1:]
				}
			}
		} else if strings.HasPrefix(key, "plan:") {
			rest := strings.TrimPrefix(key, "plan:")
			if sep := strings.Index(rest, "|"); sep > 0 {
				if planID == "" {
					planID = rest[:sep]
				}
				if vmID == "" {
					vmID = rest[sep+1:]
				}
			}
		}
	}

	// 1. Exact ID match.
	if key != "" {
		for i := range migrations {
			if strings.EqualFold(migrations[i].ID, key) {
				return i
			}
		}
	}
	// 2. Exact agent+job match.
	if agent != "" && job != "" {
		wantID := "job:" + agent + "|" + job
		for i := range migrations {
			if strings.EqualFold(migrations[i].ID, wantID) ||
				(strings.EqualFold(migrations[i].AgentID, agent) && strings.EqualFold(migrations[i].JobID, job)) {
				return i
			}
		}
	}
	// 3. Exact plan+vm match.
	if planID != "" && vmID != "" {
		wantID := "plan:" + planID + "|" + vmID
		for i := range migrations {
			if strings.EqualFold(migrations[i].ID, wantID) ||
				(strings.EqualFold(migrations[i].PlanID, planID) && strings.EqualFold(migrations[i].VMID, vmID)) {
				return i
			}
		}
	}
	// 4. Re-paired agent fallback: match by JobID or "|<job>" suffix on job: IDs.
	if job != "" {
		suffix := "|" + strings.ToLower(job)
		for i := range migrations {
			m := &migrations[i]
			if m.JobID != "" && strings.EqualFold(m.JobID, job) {
				return i
			}
			lowID := strings.ToLower(m.ID)
			if strings.HasPrefix(lowID, "job:") && strings.HasSuffix(lowID, suffix) {
				return i
			}
		}
	}
	// 5. Server-name fallback via ffSameServer (STRICT non-empty guard because
	// ffSameServer("", "") returns true), scoped to any explicit key namespace.
	if source != "" {
		best := -1
		for i := range migrations {
			m := &migrations[i]
			if strings.TrimSpace(m.Source) == "" {
				continue
			}
			if !mhKeyMatchesMigrationNamespace(key, *m) {
				continue
			}
			if ffSameServer(m.Source, source) {
				if best < 0 || mhMigrationSortTime(*m).After(mhMigrationSortTime(migrations[best])) {
					best = i
				}
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

func mhKeyMatchesMigrationNamespace(key string, m mhMigration) bool {
	lowKey := strings.ToLower(strings.TrimSpace(key))
	colon := strings.IndexByte(lowKey, ':')
	if colon <= 0 {
		return true
	}
	prefix := lowKey[:colon+1]
	lowKind := strings.ToLower(strings.TrimSpace(m.Kind))
	lowID := strings.ToLower(strings.TrimSpace(m.ID))
	switch prefix {
	case "shares:":
		return lowKind == "shares" || strings.HasPrefix(lowID, "shares:")
	case "files:", "filejob:":
		return lowKind == "files" || lowKind == "filejob" || lowKind == "filejobs" || strings.HasPrefix(lowID, "files:")
	case "volsync:":
		return lowKind == "livetarget" || lowKind == "agent" || strings.HasPrefix(lowID, "volsync:") || strings.HasPrefix(lowID, "job:")
	case "job:":
		return lowKind == "agent" || lowKind == "livetarget" || strings.HasPrefix(lowID, "job:") || strings.HasPrefix(lowID, "volsync:")
	case "plan:":
		return lowKind == "vmplan" || lowKind == "plan" || strings.HasPrefix(lowID, "plan:")
	case "receiver:":
		return lowKind == "receiver" || strings.HasPrefix(lowID, "receiver:")
	default:
		return true
	}
}

// mhCanonicalID computes the canonical migration ID from metadata.
func mhCanonicalID(meta mhMigrationMeta) string {
	if id := strings.TrimSpace(meta.ID); id != "" {
		return id
	}
	if meta.AgentID != "" && meta.JobID != "" {
		return "job:" + strings.TrimSpace(meta.AgentID) + "|" + strings.TrimSpace(meta.JobID)
	}
	if meta.PlanID != "" && meta.VMID != "" {
		return "plan:" + strings.TrimSpace(meta.PlanID) + "|" + strings.TrimSpace(meta.VMID)
	}
	if meta.Kind == "shares" && meta.Source != "" {
		return "shares:" + strings.ToLower(migrateWorkKey(meta.Source, meta.Target))
	}
	if meta.Source != "" {
		prefix := "volsync"
		if meta.Kind != "" && meta.Kind != "livetarget" {
			prefix = strings.ToLower(strings.TrimSpace(meta.Kind))
		}
		return prefix + ":" + strings.ToLower(strings.TrimSpace(meta.Source))
	}
	return ""
}

// mhEnsureMigration locates or creates a migration entry in f and coalesces
// standalone volsync:<source> records into job:<agent>|<job> when bound.
func mhEnsureMigration(f *mhFile, meta mhMigrationMeta, now time.Time) (*mhMigration, bool) {
	id := mhCanonicalID(meta)
	if id == "" {
		return nil, false
	}
	meta.ID = id
	// Parse embedded IDs if caller passed only ID.
	if strings.HasPrefix(id, "job:") && (meta.AgentID == "" || meta.JobID == "") {
		rest := strings.TrimPrefix(id, "job:")
		if sep := strings.Index(rest, "|"); sep > 0 {
			if meta.AgentID == "" {
				meta.AgentID = rest[:sep]
			}
			if meta.JobID == "" {
				meta.JobID = rest[sep+1:]
			}
		}
	} else if strings.HasPrefix(id, "plan:") && (meta.PlanID == "" || meta.VMID == "") {
		rest := strings.TrimPrefix(id, "plan:")
		if sep := strings.Index(rest, "|"); sep > 0 {
			if meta.PlanID == "" {
				meta.PlanID = rest[:sep]
			}
			if meta.VMID == "" {
				meta.VMID = rest[sep+1:]
			}
		}
	}

	idx := -1
	// 1. Exact ID match.
	for i := range f.Migrations {
		if strings.EqualFold(f.Migrations[i].ID, id) {
			idx = i
			break
		}
	}
	// 2. Re-paired job match (same JobID, different AgentID).
	if idx < 0 && meta.JobID != "" {
		for i := range f.Migrations {
			if f.Migrations[i].JobID != "" && strings.EqualFold(f.Migrations[i].JobID, meta.JobID) {
				idx = i
				break
			}
		}
	}
	// 3. Coalesce job:<agent>|<job> with an earlier volsync:<source> record.
	coalesced := false
	if strings.HasPrefix(id, "job:") && strings.TrimSpace(meta.Source) != "" {
		volIdx := -1
		for i := range f.Migrations {
			if i == idx {
				continue
			}
			m := &f.Migrations[i]
			if strings.HasPrefix(strings.ToLower(m.ID), "volsync:") && strings.TrimSpace(m.Source) != "" && ffSameServer(m.Source, meta.Source) {
				volIdx = i
				break
			}
		}
		if idx < 0 && volIdx >= 0 {
			// Upgrade the volsync:<source> record in place to job:<agent>|<job>.
			f.Migrations[volIdx].ID = id
			idx = volIdx
			coalesced = true
		} else if idx >= 0 && volIdx >= 0 {
			// Merge the separate volsync record into the bound job record and drop it.
			mhMergeMigrations(&f.Migrations[idx], f.Migrations[volIdx])
			f.Migrations = append(f.Migrations[:volIdx], f.Migrations[volIdx+1:]...)
			if volIdx < idx {
				idx--
			}
			coalesced = true
		}
	}
	// 4. If recording an unbound volsync:<source>, attach to an existing livetarget/agent job for the same source.
	if idx < 0 && strings.HasPrefix(strings.ToLower(id), "volsync:") && strings.TrimSpace(meta.Source) != "" {
		for i := range f.Migrations {
			m := &f.Migrations[i]
			if (m.Kind == "livetarget" || m.Kind == "agent") && strings.HasPrefix(strings.ToLower(m.ID), "job:") &&
				strings.TrimSpace(m.Source) != "" && ffSameServer(m.Source, meta.Source) {
				idx = i
				// Do not overwrite the richer job: ID with volsync:.
				meta.ID = m.ID
				meta.AgentID = m.AgentID
				meta.JobID = m.JobID
				break
			}
		}
	}

	created := false
	if idx < 0 {
		m := mhMigration{
			ID:         meta.ID,
			Kind:       vmNonEmpty(meta.Kind, "livetarget"),
			Name:       mhFirstNonEmpty(meta.Name, meta.Source, meta.ID),
			Source:     meta.Source,
			Target:     meta.Target,
			PlanID:     meta.PlanID,
			PlanName:   meta.PlanName,
			AgentID:    meta.AgentID,
			JobID:      meta.JobID,
			VMID:       meta.VMID,
			Method:     meta.Method,
			State:      vmNonEmpty(meta.State, "active"),
			Backfilled: meta.Backfilled,
			CreatedAt:  meta.CreatedAt,
			UpdatedAt:  now,
			Drives:     []mhDriveSummary{},
			Syncs:      []mhSyncRun{},
			Cutovers:   []mhCutoverRun{},
		}
		if m.CreatedAt.IsZero() {
			m.CreatedAt = now
		}
		if !meta.CompletedAt.IsZero() {
			m.CompletedAt = meta.CompletedAt.UTC()
		}
		f.Migrations = append(f.Migrations, m)
		idx = len(f.Migrations) - 1
		created = true
	}

	changed := created || coalesced
	m := &f.Migrations[idx]
	if mhApplyMigrationMeta(m, meta) {
		changed = true
	}
	return m, changed
}

// mhApplyMigrationMeta updates non-empty metadata fields on m and returns true
// if any field actually changed.
func mhApplyMigrationMeta(m *mhMigration, meta mhMigrationMeta) bool {
	changed := false
	if meta.ID != "" && strings.HasPrefix(meta.ID, "job:") && m.ID != meta.ID {
		m.ID = meta.ID
		changed = true
	}
	// Prefer livetarget over generic agent once volsync/livecut binds to the job;
	// never downgrade livetarget back to agent on a live or backfilled poll.
	if meta.Kind != "" && meta.Kind != m.Kind {
		if m.Kind == "" || (m.Kind == "agent" && meta.Kind == "livetarget") || (!meta.Backfilled && m.Backfilled && !(m.Kind == "livetarget" && meta.Kind == "agent")) {
			m.Kind = meta.Kind
			changed = true
		}
	}
	if meta.Name != "" && meta.Name != m.Name && (m.Name == "" || m.Name == m.ID || !meta.Backfilled) {
		m.Name = meta.Name
		changed = true
	}
	if meta.Source != "" && (m.Source == "" || (!meta.Backfilled && !strings.EqualFold(m.Source, meta.Source))) {
		m.Source = meta.Source
		changed = true
	}
	if meta.Target != "" && (m.Target == "" || (!meta.Backfilled && meta.Target != m.Target)) {
		m.Target = meta.Target
		changed = true
	}
	if meta.PlanID != "" && m.PlanID != meta.PlanID {
		m.PlanID = meta.PlanID
		changed = true
	}
	if meta.PlanName != "" && m.PlanName != meta.PlanName {
		m.PlanName = meta.PlanName
		changed = true
	}
	if meta.AgentID != "" && m.AgentID != meta.AgentID {
		m.AgentID = meta.AgentID
		changed = true
	}
	if meta.JobID != "" && m.JobID != meta.JobID {
		m.JobID = meta.JobID
		changed = true
	}
	if meta.VMID != "" && m.VMID != meta.VMID {
		m.VMID = meta.VMID
		changed = true
	}
	if meta.Method != "" && m.Method != meta.Method {
		if m.Method == "" || (!meta.Backfilled && !(m.Kind == "livetarget" && (m.Method == "files" || m.Method == "vhdx") && meta.Method == "block")) {
			m.Method = meta.Method
			changed = true
		}
	}
	if meta.State != "" && m.State != meta.State {
		// Never let stale backfill overwrite a live migration's state, downgrade
		// completed, or overwrite any specific backfilled state (completed,
		// rolled-back, failed, paused) with generic active backfill passes
		// (e.g. volsync.json / Robocopy logs). Also prevent passive agent/livetarget
		// active/paused polls from downgrading a completed migration.
		blockBackfill := meta.Backfilled && ((!m.Backfilled && m.State != "") || m.State == "completed" || (meta.State == "active" && m.State != "" && m.State != "active"))
		blockPassivePoll := m.State == "completed" && (meta.State == "active" || meta.State == "paused") && (m.Kind == "livetarget" || m.Kind == "agent" || meta.Kind == "livetarget" || meta.Kind == "agent")
		if !blockBackfill && !blockPassivePoll {
			m.State = meta.State
			changed = true
		}
	}
	if !meta.CreatedAt.IsZero() && (m.CreatedAt.IsZero() || meta.CreatedAt.UTC().Before(m.CreatedAt)) {
		m.CreatedAt = meta.CreatedAt.UTC()
		changed = true
	}
	if !meta.CompletedAt.IsZero() && (m.CompletedAt.IsZero() || meta.CompletedAt.UTC().After(m.CompletedAt)) {
		m.CompletedAt = meta.CompletedAt.UTC()
		changed = true
	}
	// Do not treat flipping Backfilled: true -> false alone as a dirty disk write;
	// clear it only once a real metadata, sync, or cutover change occurs.
	if changed && !meta.Backfilled && m.Backfilled {
		m.Backfilled = false
	}
	return changed
}

// mhMergeMigrations folds src into dst while preserving deduplication.
func mhMergeMigrations(dst *mhMigration, src mhMigration) {
	dst.PrunedSyncCount += src.PrunedSyncCount
	dst.PrunedFailedSyncCount += src.PrunedFailedSyncCount
	dst.PrunedErrorCount += src.PrunedErrorCount
	dst.PrunedActiveSeconds += src.PrunedActiveSeconds
	dst.PrunedDriveSeconds += src.PrunedDriveSeconds
	dst.PrunedBytesRead += src.PrunedBytesRead
	dst.PrunedBytesTransferred += src.PrunedBytesTransferred
	if !src.PrunedEarliestAt.IsZero() && (dst.PrunedEarliestAt.IsZero() || src.PrunedEarliestAt.Before(dst.PrunedEarliestAt)) {
		dst.PrunedEarliestAt = src.PrunedEarliestAt
	}
	if !src.PrunedLatestAt.IsZero() && src.PrunedLatestAt.After(dst.PrunedLatestAt) {
		dst.PrunedLatestAt = src.PrunedLatestAt
	}
	if !src.CreatedAt.IsZero() && (dst.CreatedAt.IsZero() || src.CreatedAt.Before(dst.CreatedAt)) {
		dst.CreatedAt = src.CreatedAt
	}
	if src.Kind == "livetarget" && (dst.Kind == "" || dst.Kind == "agent") {
		dst.Kind = "livetarget"
	}
	if dst.Kind == "livetarget" && (src.Method == "files" || src.Method == "vhdx") && (dst.Method == "" || dst.Method == "block") {
		dst.Method = src.Method
	}
	dstWasLive := !dst.Backfilled
	if src.State == "completed" && dst.State != "rolled-back" && !(src.Backfilled && dstWasLive && dst.State != "") {
		dst.State = "completed"
	}
	if !src.CompletedAt.IsZero() && (dst.CompletedAt.IsZero() || src.CompletedAt.After(dst.CompletedAt)) {
		dst.CompletedAt = src.CompletedAt
	}
	if !src.Backfilled {
		dst.Backfilled = false
	}
	for _, d := range src.Drives {
		mhMergeDriveMeta(dst, d)
	}
	syncIDs := make(map[string]bool, len(dst.Syncs))
	for _, s := range dst.Syncs {
		if s.ID != "" {
			syncIDs[s.ID] = true
		}
		if s.Seq > dst.NextSeq {
			dst.NextSeq = s.Seq
		}
	}
	for _, run := range src.Syncs {
		idx := mhFindSyncByDedupe(dst.Syncs, run.DedupeKey)
		if idx >= 0 {
			continue
		}
		for {
			dst.NextSeq++
			run.Seq = dst.NextSeq
			run.ID = fmt.Sprintf("sync-%d", run.Seq)
			if !syncIDs[run.ID] {
				break
			}
		}
		syncIDs[run.ID] = true
		dst.Syncs = append(dst.Syncs, run)
	}
	cutIDs := make(map[string]bool, len(dst.Cutovers))
	for _, c := range dst.Cutovers {
		if c.ID != "" {
			cutIDs[c.ID] = true
		}
	}
	nextCut := len(dst.Cutovers)
	for _, cut := range src.Cutovers {
		idx := mhFindCutoverByDedupe(dst.Cutovers, cut.DedupeKey)
		if idx >= 0 {
			continue
		}
		if cut.ID == "" || cutIDs[cut.ID] {
			for {
				nextCut++
				cand := fmt.Sprintf("cut-%d", nextCut)
				if !cutIDs[cand] {
					cut.ID = cand
					break
				}
			}
		}
		cutIDs[cut.ID] = true
		dst.Cutovers = append(dst.Cutovers, cut)
		if cut.Status == "done" {
			if dst.State != "rolled-back" && !(cut.Backfilled && dstWasLive && dst.State != "") {
				dst.State = "completed"
			}
			if !cut.FinishedAt.IsZero() && (dst.CompletedAt.IsZero() || cut.FinishedAt.After(dst.CompletedAt)) {
				dst.CompletedAt = cut.FinishedAt
			}
		}
	}
	mhEnforceMigrationBounds(dst)
	mhRecomputeMigration(dst)
}

func mhMergeDriveMeta(m *mhMigration, d mhDriveSummary) bool {
	key := mhNormDriveKey(d.Key)
	if key == "" {
		return false
	}
	d.Key = key
	d.LastError = mhCleanText(d.LastError, mhMaxTextLen)
	for i := range m.Drives {
		if mhNormDriveKey(m.Drives[i].Key) == key {
			cur := &m.Drives[i]
			changed := false
			if d.Label != "" && cur.Label != d.Label {
				cur.Label = d.Label
				changed = true
			}
			if d.Kind != "" && cur.Kind != d.Kind {
				cur.Kind = d.Kind
				changed = true
			}
			if d.Method != "" && cur.Method != d.Method {
				cur.Method = d.Method
				changed = true
			}
			if d.Dest != "" && cur.Dest != d.Dest {
				cur.Dest = d.Dest
				changed = true
			}
			if d.SourceBytes > 0 && cur.SourceBytes != d.SourceBytes {
				cur.SourceBytes = d.SourceBytes
				changed = true
			}
			if d.UsedBytes > 0 && cur.UsedBytes != d.UsedBytes {
				cur.UsedBytes = d.UsedBytes
				changed = true
			}
			if d.ShadowStorageBytes > 0 && cur.ShadowStorageBytes != d.ShadowStorageBytes {
				cur.ShadowStorageBytes = d.ShadowStorageBytes
				changed = true
			}
			if d.PrunedSyncCount > 0 {
				cur.PrunedSyncCount += d.PrunedSyncCount
				cur.PrunedDeltaCount += d.PrunedDeltaCount
				cur.PrunedFailedCount += d.PrunedFailedCount
				cur.PrunedErrorCount += d.PrunedErrorCount
				cur.PrunedTotalSeconds += d.PrunedTotalSeconds
				if cur.PrunedInitialSec == 0 && d.PrunedInitialSec > 0 {
					cur.PrunedInitialSec = d.PrunedInitialSec
				}
				changed = true
			}
			if !d.PrunedLastSyncAt.IsZero() && d.PrunedLastSyncAt.After(cur.PrunedLastSyncAt) {
				cur.PrunedLastSyncAt = d.PrunedLastSyncAt
				changed = true
			}
			if !d.PrunedLastOKAt.IsZero() && d.PrunedLastOKAt.After(cur.PrunedLastOKAt) {
				cur.PrunedLastOKAt = d.PrunedLastOKAt
				changed = true
			}
			return changed
		}
	}
	m.Drives = append(m.Drives, d)
	return true
}

func mhUpsertMigrationMeta(f *mhFile, meta mhMigrationMeta, now time.Time) bool {
	m, changed := mhEnsureMigration(f, meta, now)
	if m == nil || !changed {
		return false
	}
	m.UpdatedAt = now
	f.UpdatedAt = now
	mhPruneMigrations(f)
	return true
}

func mhUpsertDriveMeta(f *mhFile, meta mhMigrationMeta, d mhDriveSummary, now time.Time) bool {
	m, changed := mhEnsureMigration(f, meta, now)
	if m == nil {
		return false
	}
	if mhMergeDriveMeta(m, d) {
		changed = true
	}
	if !changed {
		return false
	}
	mhRecomputeMigration(m)
	m.UpdatedAt = now
	f.UpdatedAt = now
	mhPruneMigrations(f)
	return true
}

func mhRecordSyncInFile(f *mhFile, meta mhMigrationMeta, run mhSyncRun, now time.Time) bool {
	m, metaChanged := mhEnsureMigration(f, meta, now)
	if m == nil {
		return false
	}
	run = mhSanitizeSyncRun(run)

	idx := mhFindSyncByDedupe(m.Syncs, run.DedupeKey)
	runChanged := false
	if idx >= 0 {
		existing := m.Syncs[idx]
		// Preserve stable ID and Seq on updates.
		run.ID = existing.ID
		run.Seq = existing.Seq
		if run.Round == 0 {
			run.Round = existing.Round
		}
		// Never downgrade a recorded cutover/initial sync or cutover trigger back
		// to generic sync/scheduled on legacy re-polls after rollback or restart.
		if (existing.Kind == "cutover" || existing.Kind == "initial") && run.Kind == "sync" {
			run.Kind = existing.Kind
		}
		if existing.Trigger == "cutover" && run.Trigger == "scheduled" {
			run.Trigger = existing.Trigger
		}
		// Never overwrite a richer live record with a backfilled stub.
		if run.Backfilled && !existing.Backfilled {
			if !metaChanged {
				return false
			}
		} else if existing.Backfilled && !run.Backfilled && mhEqualSyncRunIgnoreBackfill(existing, run) {
			// Identical live poll of an already-backfilled sync run: keep untouched
			// so post-backfill polls perform zero disk writes.
			if !metaChanged {
				return false
			}
		} else if !mhEqualSyncRun(existing, run) {
			m.Syncs[idx] = run
			runChanged = true
		}
	} else {
		used := make(map[string]bool, len(m.Syncs))
		for _, s := range m.Syncs {
			if s.ID != "" {
				used[s.ID] = true
			}
		}
		m.NextSeq++
		if run.Seq <= 0 {
			run.Seq = m.NextSeq
		} else if run.Seq > m.NextSeq {
			m.NextSeq = run.Seq
		}
		if run.ID == "" || used[run.ID] {
			cand := fmt.Sprintf("sync-%d", run.Seq)
			for used[cand] {
				m.NextSeq++
				run.Seq = m.NextSeq
				cand = fmt.Sprintf("sync-%d", run.Seq)
			}
			run.ID = cand
		}
		m.Syncs = append(m.Syncs, run)
		runChanged = true
	}

	if !metaChanged && !runChanged {
		return false
	}
	if runChanged && !meta.Backfilled && m.Backfilled {
		m.Backfilled = false
	}
	mhEnforceMigrationBounds(m)
	mhRecomputeMigration(m)
	m.UpdatedAt = now
	f.UpdatedAt = now
	mhPruneMigrations(f)
	return true
}

func mhRecordSyncDriveInFile(f *mhFile, meta mhMigrationMeta, batchDedupeKey, kind, trigger string, drive mhDriveSync, errs []mhError, now time.Time) bool {
	m, metaChanged := mhEnsureMigration(f, meta, now)
	if m == nil {
		return false
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	drive = mhSanitizeDriveSync(drive)
	cleanErrs := mhSanitizeErrors(errs)

	idx := mhFindSyncByDedupe(m.Syncs, batchDedupeKey)
	runChanged := false
	if idx < 0 {
		used := make(map[string]bool, len(m.Syncs))
		for _, s := range m.Syncs {
			if s.ID != "" {
				used[s.ID] = true
			}
		}
		var runID string
		for {
			m.NextSeq++
			runID = fmt.Sprintf("sync-%d", m.NextSeq)
			if !used[runID] {
				break
			}
		}
		run := mhSyncRun{
			ID:        runID,
			DedupeKey: strings.TrimSpace(batchDedupeKey),
			Seq:       m.NextSeq,
			Kind:      vmNonEmpty(kind, "sync"),
			Trigger:   trigger,
			Drives:    []mhDriveSync{drive},
			Errors:    cleanErrs,
		}
		mhRefreshSyncFromDrives(&run)
		m.Syncs = append(m.Syncs, run)
		runChanged = true
	} else {
		existing := mhCloneSyncRun(m.Syncs[idx])
		merged := mhCloneSyncRun(existing)
		if kind == "cutover" || (kind == "initial" && merged.Kind == "sync") {
			merged.Kind = kind
		}
		if trigger != "" && merged.Trigger == "" {
			merged.Trigger = trigger
		}
		// Upsert drive by normalized key.
		driveIdx := -1
		for i := range merged.Drives {
			if mhNormDriveKey(merged.Drives[i].Key) == mhNormDriveKey(drive.Key) {
				driveIdx = i
				break
			}
		}
		if driveIdx >= 0 {
			merged.Drives[driveIdx] = drive
		} else {
			merged.Drives = append(merged.Drives, drive)
		}
		// Replace errors for this drive while keeping errors for sibling drives.
		driveKey := mhNormDriveKey(drive.Key)
		keptErrs := make([]mhError, 0, len(merged.Errors)+len(cleanErrs))
		for _, e := range merged.Errors {
			if driveKey != "" && mhNormDriveKey(e.Drive) == driveKey {
				continue
			}
			keptErrs = append(keptErrs, e)
		}
		keptErrs = append(keptErrs, cleanErrs...)
		merged.Errors = mhCapErrors(keptErrs)
		mhRefreshSyncFromDrives(&merged)
		if !mhEqualSyncRun(existing, merged) {
			m.Syncs[idx] = merged
			runChanged = true
		}
	}

	if !metaChanged && !runChanged {
		return false
	}
	if runChanged && !meta.Backfilled && m.Backfilled {
		m.Backfilled = false
	}
	mhEnforceMigrationBounds(m)
	mhRecomputeMigration(m)
	m.UpdatedAt = now
	f.UpdatedAt = now
	mhPruneMigrations(f)
	return true
}

func mhRecordCutoverInFile(f *mhFile, meta mhMigrationMeta, cut mhCutoverRun, now time.Time) bool {
	m, metaChanged := mhEnsureMigration(f, meta, now)
	if m == nil {
		return false
	}
	cut = mhSanitizeCutoverRun(cut)

	idx := mhFindCutoverByDedupe(m.Cutovers, cut.DedupeKey)
	cutChanged := false
	if idx >= 0 {
		existing := m.Cutovers[idx]
		cut.ID = existing.ID
		if cut.Backfilled && !existing.Backfilled {
			if !metaChanged {
				return false
			}
		} else if existing.Backfilled && !cut.Backfilled && mhEqualCutoverRunIgnoreBackfill(existing, cut) {
			if !metaChanged {
				return false
			}
		} else if !mhEqualCutoverRun(existing, cut) {
			m.Cutovers[idx] = cut
			cutChanged = true
		}
	} else {
		used := make(map[string]bool, len(m.Cutovers))
		for _, c := range m.Cutovers {
			if c.ID != "" {
				used[c.ID] = true
			}
		}
		if cut.ID == "" || used[cut.ID] {
			for n := len(m.Cutovers) + 1; ; n++ {
				cand := fmt.Sprintf("cut-%d", n)
				if !used[cand] {
					cut.ID = cand
					break
				}
			}
		}
		m.Cutovers = append(m.Cutovers, cut)
		cutChanged = true
	}

	if cut.Status == "done" && meta.State != "rolled-back" {
		blockLiveBackfill := cut.Backfilled && !m.Backfilled && m.State != ""
		if m.State != "completed" && !blockLiveBackfill && !(m.State == "rolled-back" && (!cutChanged || cut.Backfilled)) {
			m.State = "completed"
			metaChanged = true
		}
		if !cut.FinishedAt.IsZero() && (m.CompletedAt.IsZero() || cut.FinishedAt.After(m.CompletedAt)) {
			m.CompletedAt = cut.FinishedAt
			metaChanged = true
		}
	}

	if !metaChanged && !cutChanged {
		return false
	}
	if cutChanged && !meta.Backfilled && m.Backfilled {
		m.Backfilled = false
	}
	mhEnforceMigrationBounds(m)
	mhRecomputeMigration(m)
	m.UpdatedAt = now
	f.UpdatedAt = now
	mhPruneMigrations(f)
	return true
}

// mhRefreshSyncFromDrives recomputes a batch sync run's aggregate window,
// bytes, files, and worst status from its member drives.
func mhRefreshSyncFromDrives(run *mhSyncRun) {
	if len(run.Drives) == 0 {
		return
	}
	var earliest, latest time.Time
	var bytesRead, bytesTx, filesTotal, filesCopied, filesFailed int64
	worst := 0 // 0=ok/done, 1=warning, 2=stopped/canceled, 3=failed
	worstStatus := "ok"
	var intervals []mhInterval
	var untimed float64
	for _, d := range run.Drives {
		if !d.StartedAt.IsZero() && (earliest.IsZero() || d.StartedAt.Before(earliest)) {
			earliest = d.StartedAt
		}
		if !d.FinishedAt.IsZero() && d.FinishedAt.After(latest) {
			latest = d.FinishedAt
		}
		if !d.StartedAt.IsZero() && !d.FinishedAt.IsZero() && d.FinishedAt.After(d.StartedAt) {
			intervals = append(intervals, mhInterval{start: d.StartedAt, end: d.FinishedAt})
		} else if d.DurationSeconds > 0 {
			if d.DurationSeconds > untimed {
				untimed = d.DurationSeconds
			}
		}
		bytesRead += d.BytesRead
		bytesTx += d.BytesTransferred
		filesTotal += d.FilesTotal
		filesCopied += d.FilesCopied
		filesFailed += d.FilesFailed
		rank := mhStatusSeverity(d.Status)
		if rank > worst {
			worst = rank
			worstStatus = d.Status
		}
	}
	if !earliest.IsZero() {
		run.StartedAt = earliest.UTC()
	}
	if !latest.IsZero() {
		run.FinishedAt = latest.UTC()
	}
	if len(intervals) > 0 {
		run.DurationSeconds = mhUnionIntervalSeconds(intervals)
	} else if !earliest.IsZero() && latest.After(earliest) {
		run.DurationSeconds = latest.Sub(earliest).Seconds()
	} else if untimed > 0 {
		run.DurationSeconds = untimed
	}
	run.BytesRead = bytesRead
	run.BytesTransferred = bytesTx
	run.FilesTotal = filesTotal
	run.FilesCopied = filesCopied
	run.FilesFailed = filesFailed
	run.Status = worstStatus
	if len(run.Errors) > 0 && worst == 0 {
		run.Status = "warning"
	}
}

func mhStatusSeverity(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "error":
		return 3
	case "stopped", "canceled", "cancelled":
		return 2
	case "warning", "waiting", "attention":
		return 1
	default:
		return 0
	}
}

func mhNormStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "ok", "succeeded", "copied", "done":
		return "ok"
	case "warning", "waiting", "attention", "warn":
		return "warning"
	case "stopped":
		return "stopped"
	case "canceled", "cancelled":
		return "canceled"
	case "failed", "error", "fail":
		return "failed"
	default:
		return strings.ToLower(strings.TrimSpace(status))
	}
}

func mhSanitizeSyncRun(run mhSyncRun) mhSyncRun {
	run.DedupeKey = strings.TrimSpace(run.DedupeKey)
	run.Kind = strings.ToLower(strings.TrimSpace(run.Kind))
	if run.Kind == "" {
		run.Kind = "sync"
	}
	run.Trigger = strings.ToLower(strings.TrimSpace(run.Trigger))
	run.Status = mhNormStatus(run.Status)
	if !run.StartedAt.IsZero() {
		run.StartedAt = run.StartedAt.UTC()
	}
	if !run.FinishedAt.IsZero() {
		run.FinishedAt = run.FinishedAt.UTC()
	}
	if !run.StartedAt.IsZero() && !run.FinishedAt.IsZero() && run.FinishedAt.Before(run.StartedAt) {
		run.FinishedAt = run.StartedAt
	}
	if run.DurationSeconds < 0 || math.IsNaN(run.DurationSeconds) || math.IsInf(run.DurationSeconds, 0) {
		run.DurationSeconds = 0
	}
	if run.DurationSeconds == 0 && !run.StartedAt.IsZero() && !run.FinishedAt.IsZero() && run.FinishedAt.After(run.StartedAt) {
		run.DurationSeconds = run.FinishedAt.Sub(run.StartedAt).Seconds()
	}
	if run.StartedAt.IsZero() && !run.FinishedAt.IsZero() && run.DurationSeconds > 0 {
		run.StartedAt = run.FinishedAt.Add(-time.Duration(run.DurationSeconds * float64(time.Second))).UTC()
	}
	if run.BytesRead < 0 {
		run.BytesRead = 0
	}
	if run.BytesTransferred < 0 {
		run.BytesTransferred = 0
	}
	if run.FilesTotal < 0 {
		run.FilesTotal = 0
	}
	if run.FilesCopied < 0 {
		run.FilesCopied = 0
	}
	if run.FilesFailed < 0 {
		run.FilesFailed = 0
	}
	if run.Drives == nil {
		run.Drives = []mhDriveSync{}
	} else {
		drives := make([]mhDriveSync, len(run.Drives))
		for i, d := range run.Drives {
			drives[i] = mhSanitizeDriveSync(d)
		}
		run.Drives = drives
	}
	if run.StartedAt.IsZero() && len(run.Drives) > 0 {
		mhRefreshSyncFromDrives(&run)
	}
	run.Errors = mhSanitizeErrors(run.Errors)
	return run
}

func mhClampInt64NonNeg(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func mhSanitizeDriveSync(d mhDriveSync) mhDriveSync {
	d.Key = mhNormDriveKey(d.Key)
	d.Label = strings.TrimSpace(supportRedactString(d.Label))
	d.Kind = strings.TrimSpace(d.Kind)
	d.Method = strings.TrimSpace(d.Method)
	d.Dest = strings.TrimSpace(supportRedactString(d.Dest))
	d.Status = mhNormStatus(d.Status)
	if !d.StartedAt.IsZero() {
		d.StartedAt = d.StartedAt.UTC()
	}
	if !d.FinishedAt.IsZero() {
		d.FinishedAt = d.FinishedAt.UTC()
	}
	if !d.StartedAt.IsZero() && !d.FinishedAt.IsZero() && d.FinishedAt.Before(d.StartedAt) {
		d.FinishedAt = d.StartedAt
	}
	d.DurationSeconds = mhClampNonNeg(d.DurationSeconds)
	d.CopySeconds = mhClampNonNeg(d.CopySeconds)
	d.ShadowSeconds = mhClampNonNeg(d.ShadowSeconds)
	d.VerifySeconds = mhClampNonNeg(d.VerifySeconds)
	d.LinksSeconds = mhClampNonNeg(d.LinksSeconds)
	d.BytesTotal = mhClampInt64NonNeg(d.BytesTotal)
	d.BytesRead = mhClampInt64NonNeg(d.BytesRead)
	d.BytesTransferred = mhClampInt64NonNeg(d.BytesTransferred)
	d.ShadowBytes = mhClampInt64NonNeg(d.ShadowBytes)
	d.UsedBytes = mhClampInt64NonNeg(d.UsedBytes)
	d.ShadowStorage = mhClampInt64NonNeg(d.ShadowStorage)
	d.FilesTotal = mhClampInt64NonNeg(d.FilesTotal)
	d.FilesCopied = mhClampInt64NonNeg(d.FilesCopied)
	d.FilesSkipped = mhClampInt64NonNeg(d.FilesSkipped)
	d.FilesFailed = mhClampInt64NonNeg(d.FilesFailed)
	if d.DurationSeconds == 0 && !d.StartedAt.IsZero() && !d.FinishedAt.IsZero() && d.FinishedAt.After(d.StartedAt) {
		d.DurationSeconds = d.FinishedAt.Sub(d.StartedAt).Seconds()
	}
	d.RateBps = mhClampNonNeg(d.RateBps)
	if d.RateBps == 0 && d.DurationSeconds > 0 {
		if d.BytesTransferred > 0 {
			rateSec := d.DurationSeconds
			if d.CopySeconds > 0 && d.ShadowSeconds == 0 && d.LinksSeconds == 0 {
				rateSec = d.CopySeconds
			}
			d.RateBps = float64(d.BytesTransferred) / rateSec
		} else if d.BytesRead > 0 {
			d.RateBps = float64(d.BytesRead) / d.DurationSeconds
		}
	}
	d.Error = mhCleanText(d.Error, mhMaxTextLen)
	d.Note = mhCleanText(d.Note, mhMaxTextLen)
	return d
}

func mhSanitizeCutoverRun(cut mhCutoverRun) mhCutoverRun {
	cut.DedupeKey = strings.TrimSpace(cut.DedupeKey)
	cut.Status = strings.ToLower(strings.TrimSpace(cut.Status))
	if cut.Status == "" {
		cut.Status = "done"
	}
	if !cut.StartedAt.IsZero() {
		cut.StartedAt = cut.StartedAt.UTC()
	}
	if !cut.FinishedAt.IsZero() {
		cut.FinishedAt = cut.FinishedAt.UTC()
	}
	if !cut.StartedAt.IsZero() && !cut.FinishedAt.IsZero() && cut.FinishedAt.Before(cut.StartedAt) {
		cut.FinishedAt = cut.StartedAt
	}
	cut.DurationSeconds = mhClampNonNeg(cut.DurationSeconds)
	cut.Phases = mhEnsureCanonicalPhases(cut.Phases)
	if cut.DurationSeconds == 0 {
		if !cut.StartedAt.IsZero() && !cut.FinishedAt.IsZero() && cut.FinishedAt.After(cut.StartedAt) {
			cut.DurationSeconds = cut.FinishedAt.Sub(cut.StartedAt).Seconds()
		} else {
			var sum float64
			for _, p := range cut.Phases {
				sum += p.DurationSeconds
			}
			cut.DurationSeconds = sum
		}
	}
	cut.Errors = mhSanitizeErrors(cut.Errors)
	return cut
}

// mhEnsureCanonicalPhases guarantees every mhCutoverRun has the exact 4
// canonical phases in order, with redacted details and non-negative durations.
func mhEnsureCanonicalPhases(in []mhCutoverPhase) []mhCutoverPhase {
	byID := map[string]mhCutoverPhase{}
	for _, p := range in {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			continue
		}
		p.DurationSeconds = mhClampNonNeg(p.DurationSeconds)
		p.Detail = mhCleanText(p.Detail, mhMaxTextLen)
		if !p.StartedAt.IsZero() {
			p.StartedAt = p.StartedAt.UTC()
		}
		if !p.FinishedAt.IsZero() {
			p.FinishedAt = p.FinishedAt.UTC()
		}
		if !p.StartedAt.IsZero() && !p.FinishedAt.IsZero() && p.FinishedAt.Before(p.StartedAt) {
			p.FinishedAt = p.StartedAt
		}
		if p.Status == "" {
			p.Status = "skipped"
		}
		byID[id] = p
	}
	defs := []struct{ id, title string }{
		{mhPhaseFinalCopySource, mhTitleFinalCopySource},
		{mhPhaseTurnOffSource, mhTitleTurnOffSource},
		{mhPhaseFinalCopyDest, mhTitleFinalCopyDest},
		{mhPhaseRebootDest, mhTitleRebootDest},
	}
	out := make([]mhCutoverPhase, len(defs))
	for i, def := range defs {
		if p, ok := byID[def.id]; ok {
			p.ID = def.id
			p.Title = def.title
			out[i] = p
		} else {
			out[i] = mhCutoverPhase{ID: def.id, Title: def.title, Status: "skipped"}
		}
	}
	return out
}

func mhSanitizeErrors(in []mhError) []mhError {
	if len(in) == 0 {
		return []mhError{}
	}
	out := make([]mhError, 0, len(in))
	for _, e := range in {
		e.Scope = strings.TrimSpace(e.Scope)
		e.Drive = mhNormDriveKey(e.Drive)
		e.Code = strings.TrimSpace(e.Code)
		e.Message = mhCleanText(e.Message, mhMaxTextLen)
		e.Detail = mhCleanText(e.Detail, mhMaxTextLen)
		if e.Message == "" && e.Detail == "" && len(e.SampleFiles) == 0 {
			continue
		}
		if !e.At.IsZero() {
			e.At = e.At.UTC()
		}
		if len(e.SampleFiles) > 0 {
			limit := len(e.SampleFiles)
			if limit > mhMaxFailedSamples {
				limit = mhMaxFailedSamples
			}
			samples := make([]string, 0, limit)
			for i := 0; i < limit; i++ {
				cleaned := mhCleanText(e.SampleFiles[i], mhMaxTextLen)
				if cleaned != "" {
					samples = append(samples, cleaned)
				}
			}
			e.SampleFiles = samples
		} else {
			e.SampleFiles = nil
		}
		out = append(out, e)
		if len(out) >= mhMaxErrorsPerSync {
			break
		}
	}
	return out
}

func mhCapErrors(in []mhError) []mhError {
	if len(in) <= mhMaxErrorsPerSync {
		if in == nil {
			return []mhError{}
		}
		return in
	}
	return in[len(in)-mhMaxErrorsPerSync:]
}

func mhCleanText(s string, maxLen int) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	s = strings.TrimSpace(supportRedactString(s))
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	out := s[:maxLen]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	return strings.TrimSpace(out) + "..."
}

func mhFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func mhBaseName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	b := filepath.Base(strings.ReplaceAll(p, `\`, "/"))
	if b == "." || b == "/" {
		return ""
	}
	return b
}

func mhClampNonNeg(v float64) float64 {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func mhNormDriveKey(key string) string {
	k := strings.TrimSpace(key)
	if len(k) == 1 && ((k[0] >= 'a' && k[0] <= 'z') || (k[0] >= 'A' && k[0] <= 'Z')) {
		return strings.ToUpper(k) + ":"
	}
	if len(k) == 2 && k[1] == ':' && ((k[0] >= 'a' && k[0] <= 'z') || (k[0] >= 'A' && k[0] <= 'Z')) {
		return strings.ToUpper(k)
	}
	return k
}

type mhInterval struct {
	start time.Time
	end   time.Time
}

func mhUnionIntervalSeconds(intervals []mhInterval) float64 {
	if len(intervals) == 0 {
		return 0
	}
	sorted := make([]mhInterval, 0, len(intervals))
	for _, iv := range intervals {
		if iv.start.IsZero() || iv.end.IsZero() || !iv.end.After(iv.start) {
			continue
		}
		sorted = append(sorted, iv)
	}
	if len(sorted) == 0 {
		return 0
	}
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].start.Equal(sorted[j].start) {
			return sorted[i].start.Before(sorted[j].start)
		}
		return sorted[i].end.Before(sorted[j].end)
	})
	curStart, curEnd := sorted[0].start, sorted[0].end
	var total float64
	for i := 1; i < len(sorted); i++ {
		iv := sorted[i]
		if !iv.start.After(curEnd) {
			if iv.end.After(curEnd) {
				curEnd = iv.end
			}
			continue
		}
		total += curEnd.Sub(curStart).Seconds()
		curStart, curEnd = iv.start, iv.end
	}
	total += curEnd.Sub(curStart).Seconds()
	if total < 0 {
		return 0
	}
	return total
}

// mhComputeActiveSeconds calculates exact active seconds across kept syncs and
// cutovers by merging all overlapping [StartedAt, FinishedAt] intervals.
func mhComputeActiveSeconds(syncs []mhSyncRun, cutovers []mhCutoverRun) float64 {
	var intervals []mhInterval
	var untimed float64
	for _, s := range syncs {
		usedDrives := false
		if len(s.Drives) > 0 {
			var dIntervals []mhInterval
			var dMin, dMax time.Time
			allTimed := true
			for _, d := range s.Drives {
				if !d.StartedAt.IsZero() && !d.FinishedAt.IsZero() && d.FinishedAt.After(d.StartedAt) {
					rawEnd := d.FinishedAt
					end := rawEnd
					if d.DurationSeconds > 0 && rawEnd.Sub(d.StartedAt).Seconds() > d.DurationSeconds+1 {
						end = d.StartedAt.Add(time.Duration(d.DurationSeconds * float64(time.Second)))
					}
					dIntervals = append(dIntervals, mhInterval{start: d.StartedAt, end: end})
					if dMin.IsZero() || d.StartedAt.Before(dMin) {
						dMin = d.StartedAt
					}
					if rawEnd.After(dMax) {
						dMax = rawEnd
					}
				} else {
					allTimed = false
				}
			}
			// If the sync run span matches the drive span (e.g. parallel volsync batch),
			// use individual drive intervals so any gaps between drives aren't counted
			// while overlaps are merged.
			if allTimed && len(dIntervals) > 0 && (s.StartedAt.IsZero() || (s.StartedAt.Equal(dMin) && s.FinishedAt.Equal(dMax))) {
				intervals = append(intervals, dIntervals...)
				usedDrives = true
			}
		}
		if !usedDrives {
			if !s.StartedAt.IsZero() && !s.FinishedAt.IsZero() && s.FinishedAt.After(s.StartedAt) {
				end := s.FinishedAt
				if s.DurationSeconds > 0 && end.Sub(s.StartedAt).Seconds() > s.DurationSeconds+1 {
					end = s.StartedAt.Add(time.Duration(s.DurationSeconds * float64(time.Second)))
				}
				intervals = append(intervals, mhInterval{start: s.StartedAt, end: end})
			} else if s.DurationSeconds > 0 {
				untimed += s.DurationSeconds
			}
		}
	}
	for _, c := range cutovers {
		if !c.StartedAt.IsZero() && !c.FinishedAt.IsZero() && c.FinishedAt.After(c.StartedAt) {
			intervals = append(intervals, mhInterval{start: c.StartedAt, end: c.FinishedAt})
		} else if c.DurationSeconds > 0 {
			untimed += c.DurationSeconds
		}
	}
	return mhUnionIntervalSeconds(intervals) + untimed
}

// mhEnforceMigrationBounds bounds Syncs, Cutovers, Errors, and SampleFiles
// while folding any evicted entries into pruned accumulators so cumulative
// totals never shrink.
func mhEnforceMigrationBounds(m *mhMigration) {
	if len(m.Syncs) > mhMaxSyncsPerMigration {
		mhSortSyncsChronological(m.Syncs)
		activeBefore := mhComputeActiveSeconds(m.Syncs, m.Cutovers)
		keep := make([]bool, len(m.Syncs))
		keptCount := 0

		// 1. Preserve the earliest initial sync (or earliest overall sync).
		initialIdx := -1
		for i, s := range m.Syncs {
			if s.Kind == "initial" {
				initialIdx = i
				break
			}
		}
		if initialIdx < 0 && len(m.Syncs) > 0 {
			initialIdx = 0
		}
		if initialIdx >= 0 {
			keep[initialIdx] = true
			keptCount++
		}

		// 2. Preserve newest cutover syncs up to mhMaxKeptCutoverSyncs.
		cutKept := 0
		for i := len(m.Syncs) - 1; i >= 0 && keptCount < mhMaxSyncsPerMigration && cutKept < mhMaxKeptCutoverSyncs; i-- {
			if keep[i] {
				continue
			}
			if m.Syncs[i].Kind == "cutover" || m.Syncs[i].Trigger == "cutover" {
				keep[i] = true
				keptCount++
				cutKept++
			}
		}

		// 3. Preserve newest error/warning syncs up to mhMaxKeptErrorSyncs.
		errKept := 0
		for i := len(m.Syncs) - 1; i >= 0 && keptCount < mhMaxSyncsPerMigration && errKept < mhMaxKeptErrorSyncs; i-- {
			if keep[i] {
				continue
			}
			if mhSyncHasError(m.Syncs[i]) {
				keep[i] = true
				keptCount++
				errKept++
			}
		}

		// 4. Fill remaining slots with the newest syncs.
		for i := len(m.Syncs) - 1; i >= 0 && keptCount < mhMaxSyncsPerMigration; i-- {
			if keep[i] {
				continue
			}
			keep[i] = true
			keptCount++
		}

		kept := make([]mhSyncRun, 0, keptCount)
		evicted := make([]mhSyncRun, 0, len(m.Syncs)-keptCount)
		for i, s := range m.Syncs {
			if keep[i] {
				kept = append(kept, s)
			} else {
				evicted = append(evicted, s)
			}
		}

		activeAfter := mhComputeActiveSeconds(kept, m.Cutovers)
		if delta := activeBefore - activeAfter; delta > 0 {
			m.PrunedActiveSeconds += delta
		}

		driveByKey := map[string]int{}
		for i := range m.Drives {
			driveByKey[mhNormDriveKey(m.Drives[i].Key)] = i
		}
		for _, ev := range evicted {
			m.PrunedSyncCount++
			if mhIsFailedSync(ev) {
				m.PrunedFailedSyncCount++
			}
			m.PrunedErrorCount += mhSyncErrorCount(ev)
			m.PrunedBytesRead += ev.BytesRead
			m.PrunedBytesTransferred += ev.BytesTransferred
			mhExpandPrunedSpan(m, ev.StartedAt, ev.FinishedAt)
			for _, d := range ev.Drives {
				m.PrunedDriveSeconds += d.DurationSeconds
				dk := mhNormDriveKey(d.Key)
				if dk == "" {
					continue
				}
				di, ok := driveByKey[dk]
				if !ok {
					m.Drives = append(m.Drives, mhDriveSummary{Key: dk, Label: d.Label, Kind: d.Kind, Method: d.Method, Dest: d.Dest})
					di = len(m.Drives) - 1
					driveByKey[dk] = di
				}
				ds := &m.Drives[di]
				ds.PrunedSyncCount++
				if ev.Kind != "initial" {
					ds.PrunedDeltaCount++
				}
				if d.Status == "failed" {
					ds.PrunedFailedCount++
				}
				ds.PrunedErrorCount += mhDriveErrorCount(ev, d)
				ds.PrunedTotalSeconds += d.DurationSeconds
				if ev.Kind == "initial" && ds.PrunedInitialSec == 0 && d.DurationSeconds > 0 {
					ds.PrunedInitialSec = d.DurationSeconds
				}
				ts := d.FinishedAt
				if ts.IsZero() {
					ts = ev.FinishedAt
				}
				if ts.IsZero() {
					ts = d.StartedAt
				}
				if !ts.IsZero() && ts.After(ds.PrunedLastSyncAt) {
					ds.PrunedLastSyncAt = ts
				}
				if mhIsDriveOK(d) && !ts.IsZero() && ts.After(ds.PrunedLastOKAt) {
					ds.PrunedLastOKAt = ts
				}
			}
		}
		m.Syncs = kept
	}

	if len(m.Cutovers) > mhMaxCutoversPerMig {
		mhSortCutoversChronological(m.Cutovers)
		activeBefore := mhComputeActiveSeconds(m.Syncs, m.Cutovers)
		dropCount := len(m.Cutovers) - mhMaxCutoversPerMig
		evicted := m.Cutovers[:dropCount]
		kept := append([]mhCutoverRun(nil), m.Cutovers[dropCount:]...)
		activeAfter := mhComputeActiveSeconds(m.Syncs, kept)
		if delta := activeBefore - activeAfter; delta > 0 {
			m.PrunedActiveSeconds += delta
		}
		for _, ev := range evicted {
			m.PrunedErrorCount += len(ev.Errors)
			mhExpandPrunedSpan(m, ev.StartedAt, ev.FinishedAt)
		}
		m.Cutovers = kept
	}
}

func mhExpandPrunedSpan(m *mhMigration, start, finish time.Time) {
	if !start.IsZero() {
		if m.PrunedEarliestAt.IsZero() || start.Before(m.PrunedEarliestAt) {
			m.PrunedEarliestAt = start
		}
		if start.After(m.PrunedLatestAt) {
			m.PrunedLatestAt = start
		}
	}
	if !finish.IsZero() {
		if m.PrunedEarliestAt.IsZero() || finish.Before(m.PrunedEarliestAt) {
			m.PrunedEarliestAt = finish
		}
		if finish.After(m.PrunedLatestAt) {
			m.PrunedLatestAt = finish
		}
	}
}

func mhPruneMigrations(f *mhFile) {
	if len(f.Migrations) <= mhMaxMigrations {
		return
	}
	// Evict oldest completed/backfilled migrations first before active ones.
	for len(f.Migrations) > mhMaxMigrations {
		drop := -1
		for i := range f.Migrations {
			if drop < 0 {
				drop = i
				continue
			}
			a, b := f.Migrations[i], f.Migrations[drop]
			aActive := a.State == "active" || a.State == "paused"
			bActive := b.State == "active" || b.State == "paused"
			if aActive != bActive {
				if !aActive {
					drop = i
				}
				continue
			}
			if mhMigrationSortTime(a).Before(mhMigrationSortTime(b)) {
				drop = i
			}
		}
		if drop < 0 {
			break
		}
		f.Migrations = append(f.Migrations[:drop], f.Migrations[drop+1:]...)
	}
}

// mhRecomputeMigration recalculates all migration-level totals and per-drive
// rolling summaries from kept runs + pruned-carry accumulators.
func mhRecomputeMigration(m *mhMigration) {
	mhSortSyncsChronological(m.Syncs)
	mhSortCutoversChronological(m.Cutovers)

	type driveAccum struct {
		summary   mhDriveSummary
		deltaSecs []float64
		rates     []float64
		// whole: the first copy is complete. Its stopped attempts count
		// toward its time (rule 711).
		whole bool
	}
	accums := map[string]*driveAccum{}
	// Seed from existing drive metadata and pruned-carry fields.
	for _, existing := range m.Drives {
		key := mhNormDriveKey(existing.Key)
		if key == "" {
			continue
		}
		accums[key] = &driveAccum{
			summary: mhDriveSummary{
				Key:                key,
				Label:              existing.Label,
				Kind:               existing.Kind,
				Method:             existing.Method,
				Dest:               existing.Dest,
				SourceBytes:        existing.SourceBytes,
				UsedBytes:          existing.UsedBytes,
				ShadowStorageBytes: existing.ShadowStorageBytes,
				SyncCount:          existing.PrunedSyncCount,
				DeltaCount:         existing.PrunedDeltaCount,
				FailedCount:        existing.PrunedFailedCount,
				ErrorCount:         existing.PrunedErrorCount,
				TotalSeconds:       existing.PrunedTotalSeconds,
				InitialSeconds:     existing.PrunedInitialSec,
				LastSyncAt:         existing.PrunedLastSyncAt,
				LastOKAt:           existing.PrunedLastOKAt,
				PrunedSyncCount:    existing.PrunedSyncCount,
				PrunedDeltaCount:   existing.PrunedDeltaCount,
				PrunedFailedCount:  existing.PrunedFailedCount,
				PrunedErrorCount:   existing.PrunedErrorCount,
				PrunedTotalSeconds: existing.PrunedTotalSeconds,
				PrunedInitialSec:   existing.PrunedInitialSec,
				PrunedLastSyncAt:   existing.PrunedLastSyncAt,
				PrunedLastOKAt:     existing.PrunedLastOKAt,
			},
		}
	}

	var firstSync, lastSync, earliestAll, latestAll time.Time
	if !m.PrunedEarliestAt.IsZero() {
		firstSync = m.PrunedEarliestAt
		earliestAll = m.PrunedEarliestAt
	}
	if !m.PrunedLatestAt.IsZero() {
		lastSync = m.PrunedLatestAt
		latestAll = m.PrunedLatestAt
	}

	syncCount := m.PrunedSyncCount
	failedSyncCount := m.PrunedFailedSyncCount
	errorCount := m.PrunedErrorCount
	totalDriveSeconds := m.PrunedDriveSeconds
	totalBytesRead := m.PrunedBytesRead
	totalBytesTransferred := m.PrunedBytesTransferred

	for _, s := range m.Syncs {
		syncCount++
		if mhIsFailedSync(s) {
			failedSyncCount++
		}
		errorCount += mhSyncErrorCount(s)
		totalBytesRead += s.BytesRead
		totalBytesTransferred += s.BytesTransferred

		sStart := s.StartedAt
		if sStart.IsZero() {
			sStart = s.FinishedAt
		}
		sEnd := s.FinishedAt
		if sEnd.IsZero() {
			sEnd = s.StartedAt
		}
		if !sStart.IsZero() && !sEnd.IsZero() && sEnd.Before(sStart) {
			sEnd = sStart
		}
		if !sStart.IsZero() {
			if firstSync.IsZero() || sStart.Before(firstSync) {
				firstSync = sStart
			}
			if earliestAll.IsZero() || sStart.Before(earliestAll) {
				earliestAll = sStart
			}
		}
		if !sEnd.IsZero() {
			if sEnd.After(lastSync) {
				lastSync = sEnd
			}
			if sEnd.After(latestAll) {
				latestAll = sEnd
			}
		}

		for _, d := range s.Drives {
			totalDriveSeconds += d.DurationSeconds
			dk := mhNormDriveKey(d.Key)
			if dk == "" {
				continue
			}
			acc, ok := accums[dk]
			if !ok {
				acc = &driveAccum{summary: mhDriveSummary{Key: dk}}
				accums[dk] = acc
			}
			ds := &acc.summary
			if d.Label != "" {
				ds.Label = d.Label
			}
			if d.Kind != "" {
				ds.Kind = d.Kind
			}
			if d.Method != "" {
				ds.Method = d.Method
			}
			if d.Dest != "" {
				ds.Dest = d.Dest
			}
			if d.BytesTotal > 0 {
				ds.SourceBytes = d.BytesTotal
			}
			if d.UsedBytes > 0 {
				ds.UsedBytes = d.UsedBytes
			}
			if d.ShadowStorage > 0 {
				ds.ShadowStorageBytes = d.ShadowStorage
			}
			ds.SyncCount++
			ds.TotalSeconds += d.DurationSeconds
			if d.DurationSeconds > 0 {
				ds.LastSeconds = d.DurationSeconds
			}
			if s.Kind == "initial" {
				if !acc.whole && ds.PrunedInitialSec == 0 && d.DurationSeconds > 0 {
					ds.InitialSeconds += d.DurationSeconds
				}
				acc.whole = acc.whole || d.Status == "ok" || d.Status == "done" || d.Status == "warning"
			} else {
				ds.DeltaCount++
				if d.DurationSeconds > 0 && (d.Status == "ok" || d.Status == "done" || d.Status == "warning") {
					acc.deltaSecs = append(acc.deltaSecs, d.DurationSeconds)
				}
			}
			if d.Status == "failed" {
				ds.FailedCount++
			}
			ds.ErrorCount += mhDriveErrorCount(s, d)
			if d.RateBps > 0 && (d.Status == "ok" || d.Status == "done" || d.Status == "warning") {
				if d.BytesTransferred >= 1024 || d.BytesRead >= 1024 || (d.BytesTransferred == 0 && d.BytesRead == 0) {
					acc.rates = append(acc.rates, d.RateBps)
				}
			}
			ts := d.FinishedAt
			if ts.IsZero() {
				ts = sEnd
			}
			if !ts.IsZero() && !ts.Before(ds.LastSyncAt) {
				ds.LastSyncAt = ts
				if d.Error != "" {
					ds.LastError = d.Error
				} else if mhIsDriveOK(d) {
					ds.LastError = ""
				}
			} else if d.Error != "" && ds.LastSyncAt.IsZero() {
				ds.LastError = d.Error
			}
			if mhIsDriveOK(d) && !ts.IsZero() && ts.After(ds.LastOKAt) {
				ds.LastOKAt = ts
			}
		}
	}

	for _, c := range m.Cutovers {
		errorCount += len(c.Errors)
		cStart := c.StartedAt
		if cStart.IsZero() {
			cStart = c.FinishedAt
		}
		cEnd := c.FinishedAt
		if cEnd.IsZero() {
			cEnd = c.StartedAt
		}
		if !cStart.IsZero() && !cEnd.IsZero() && cEnd.Before(cStart) {
			cEnd = cStart
		}
		if !cStart.IsZero() && (earliestAll.IsZero() || cStart.Before(earliestAll)) {
			earliestAll = cStart
		}
		if !cEnd.IsZero() && cEnd.After(latestAll) {
			latestAll = cEnd
		}
	}
	if !m.CompletedAt.IsZero() && !firstSync.IsZero() && m.CompletedAt.After(latestAll) {
		latestAll = m.CompletedAt
	}

	drives := make([]mhDriveSummary, 0, len(accums))
	for _, acc := range accums {
		acc.summary.MedianDeltaSeconds = mhMedianFloat64(acc.deltaSecs)
		acc.summary.MedianRateBps = mhMedianFloat64(acc.rates)
		drives = append(drives, acc.summary)
	}
	sort.Slice(drives, func(i, j int) bool {
		return strings.ToLower(drives[i].Key) < strings.ToLower(drives[j].Key)
	})

	if !firstSync.IsZero() && !lastSync.IsZero() && lastSync.Before(firstSync) {
		lastSync = firstSync
	}
	m.Drives = drives
	m.FirstSyncAt = firstSync
	m.LastSyncAt = lastSync
	m.SyncCount = syncCount
	m.FailedSyncCount = failedSyncCount
	m.ErrorCount = errorCount
	m.TotalDriveSeconds = totalDriveSeconds
	m.TotalBytesRead = totalBytesRead
	m.TotalBytesTransferred = totalBytesTransferred
	m.TotalActiveSeconds = m.PrunedActiveSeconds + mhComputeActiveSeconds(m.Syncs, m.Cutovers)
	if !earliestAll.IsZero() && latestAll.After(earliestAll) {
		m.TotalWallSeconds = latestAll.Sub(earliestAll).Seconds()
	} else {
		m.TotalWallSeconds = 0
	}
	if m.Syncs == nil {
		m.Syncs = []mhSyncRun{}
	}
	if m.Cutovers == nil {
		m.Cutovers = []mhCutoverRun{}
	}
}

func mhNormalizeMigration(m *mhMigration) {
	m.Name = strings.TrimSpace(supportRedactString(m.Name))
	m.Source = strings.TrimSpace(supportRedactString(m.Source))
	m.Target = strings.TrimSpace(supportRedactString(m.Target))
	m.PlanName = strings.TrimSpace(supportRedactString(m.PlanName))

	if m.Drives == nil {
		m.Drives = []mhDriveSummary{}
	} else {
		for i := range m.Drives {
			d := &m.Drives[i]
			d.Key = mhNormDriveKey(d.Key)
			d.Label = strings.TrimSpace(supportRedactString(d.Label))
			d.Dest = strings.TrimSpace(supportRedactString(d.Dest))
			d.SourceBytes = mhClampInt64NonNeg(d.SourceBytes)
			d.UsedBytes = mhClampInt64NonNeg(d.UsedBytes)
			d.ShadowStorageBytes = mhClampInt64NonNeg(d.ShadowStorageBytes)
			d.TotalSeconds = mhClampNonNeg(d.TotalSeconds)
			d.InitialSeconds = mhClampNonNeg(d.InitialSeconds)
			d.LastSeconds = mhClampNonNeg(d.LastSeconds)
			d.MedianDeltaSeconds = mhClampNonNeg(d.MedianDeltaSeconds)
			d.MedianRateBps = mhClampNonNeg(d.MedianRateBps)
			d.PrunedTotalSeconds = mhClampNonNeg(d.PrunedTotalSeconds)
			d.PrunedInitialSec = mhClampNonNeg(d.PrunedInitialSec)
			d.LastError = mhCleanText(d.LastError, mhMaxTextLen)
		}
	}

	m.PrunedActiveSeconds = mhClampNonNeg(m.PrunedActiveSeconds)
	m.PrunedDriveSeconds = mhClampNonNeg(m.PrunedDriveSeconds)
	m.PrunedBytesRead = mhClampInt64NonNeg(m.PrunedBytesRead)
	m.PrunedBytesTransferred = mhClampInt64NonNeg(m.PrunedBytesTransferred)

	if m.Syncs == nil {
		m.Syncs = []mhSyncRun{}
	} else {
		seenSync := make(map[string]int, len(m.Syncs))
		deduped := make([]mhSyncRun, 0, len(m.Syncs))
		for i := range m.Syncs {
			s := mhSanitizeSyncRun(m.Syncs[i])
			if s.Seq > m.NextSeq {
				m.NextSeq = s.Seq
			}
			if s.DedupeKey != "" {
				if prevIdx, exists := seenSync[s.DedupeKey]; exists {
					if !s.Backfilled && deduped[prevIdx].Backfilled {
						deduped[prevIdx] = s
					}
					continue
				}
				seenSync[s.DedupeKey] = len(deduped)
			}
			deduped = append(deduped, s)
		}
		m.Syncs = deduped
	}

	if m.Cutovers == nil {
		m.Cutovers = []mhCutoverRun{}
	} else {
		seenCut := make(map[string]int, len(m.Cutovers))
		dedupedCuts := make([]mhCutoverRun, 0, len(m.Cutovers))
		for i := range m.Cutovers {
			c := mhSanitizeCutoverRun(m.Cutovers[i])
			if c.DedupeKey != "" {
				if prevIdx, exists := seenCut[c.DedupeKey]; exists {
					if !c.Backfilled && dedupedCuts[prevIdx].Backfilled {
						dedupedCuts[prevIdx] = c
					}
					continue
				}
				seenCut[c.DedupeKey] = len(dedupedCuts)
			}
			dedupedCuts = append(dedupedCuts, c)
		}
		m.Cutovers = dedupedCuts
	}

	mhEnforceMigrationBounds(m)
	mhRecomputeMigration(m)
}

func mhIsFailedSync(s mhSyncRun) bool {
	return s.Status == "failed"
}

func mhSyncHasError(s mhSyncRun) bool {
	return s.Status == "failed" || s.Status == "warning" || len(s.Errors) > 0 || s.FilesFailed > 0
}

func mhSyncErrorCount(s mhSyncRun) int {
	if len(s.Errors) > 0 {
		return len(s.Errors)
	}
	count := 0
	for _, d := range s.Drives {
		if d.Error != "" || d.Status == "failed" {
			count++
		}
	}
	if count == 0 && (s.Status == "failed" || s.FilesFailed > 0) {
		return 1
	}
	return count
}

func mhDriveErrorCount(s mhSyncRun, d mhDriveSync) int {
	dk := mhNormDriveKey(d.Key)
	matched := 0
	for _, e := range s.Errors {
		if dk != "" && mhNormDriveKey(e.Drive) == dk {
			matched++
		}
	}
	if matched > 0 {
		return matched
	}
	if d.Error != "" || d.Status == "failed" || d.FilesFailed > 0 {
		return 1
	}
	return 0
}

func mhIsDriveOK(d mhDriveSync) bool {
	return (d.Status == "ok" || d.Status == "done") && d.Error == "" && d.FilesFailed == 0
}

func mhMedianFloat64(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}

func mhSortSyncsChronological(syncs []mhSyncRun) {
	sort.SliceStable(syncs, func(i, j int) bool {
		ti := mhSyncSortTime(syncs[i])
		tj := mhSyncSortTime(syncs[j])
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return syncs[i].Seq < syncs[j].Seq
	})
}

func mhSortCutoversChronological(cuts []mhCutoverRun) {
	sort.SliceStable(cuts, func(i, j int) bool {
		ti := cuts[i].StartedAt
		if ti.IsZero() {
			ti = cuts[i].FinishedAt
		}
		tj := cuts[j].StartedAt
		if tj.IsZero() {
			tj = cuts[j].FinishedAt
		}
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return cuts[i].ID < cuts[j].ID
	})
}

func mhSyncSortTime(s mhSyncRun) time.Time {
	if !s.StartedAt.IsZero() {
		return s.StartedAt
	}
	return s.FinishedAt
}

func mhMigrationSortTime(m mhMigration) time.Time {
	best := m.LastSyncAt
	if m.CompletedAt.After(best) {
		best = m.CompletedAt
	}
	if m.UpdatedAt.After(best) {
		best = m.UpdatedAt
	}
	if best.IsZero() {
		best = m.CreatedAt
	}
	return best
}

func mhFindSyncByDedupe(syncs []mhSyncRun, dedupeKey string) int {
	if dedupeKey == "" {
		return -1
	}
	for i := range syncs {
		if syncs[i].DedupeKey == dedupeKey {
			return i
		}
	}
	return -1
}

func mhFindCutoverByDedupe(cuts []mhCutoverRun, dedupeKey string) int {
	if dedupeKey == "" {
		return -1
	}
	for i := range cuts {
		if cuts[i].DedupeKey == dedupeKey {
			return i
		}
	}
	return -1
}

func mhMetaFromMigration(m mhMigration) mhMigrationMeta {
	return mhMigrationMeta{
		ID:          m.ID,
		Kind:        m.Kind,
		Name:        m.Name,
		Source:      m.Source,
		Target:      m.Target,
		PlanID:      m.PlanID,
		PlanName:    m.PlanName,
		AgentID:     m.AgentID,
		JobID:       m.JobID,
		VMID:        m.VMID,
		Method:      m.Method,
		State:       m.State,
		Backfilled:  m.Backfilled,
		CreatedAt:   m.CreatedAt,
		CompletedAt: m.CompletedAt,
	}
}

func mhEqualSyncRun(a, b mhSyncRun) bool {
	if a.DedupeKey != b.DedupeKey || a.Round != b.Round || a.Kind != b.Kind || a.Trigger != b.Trigger ||
		!a.StartedAt.Equal(b.StartedAt) || !a.FinishedAt.Equal(b.FinishedAt) ||
		!mhFloatEq(a.DurationSeconds, b.DurationSeconds) || a.Status != b.Status ||
		a.BytesRead != b.BytesRead || a.BytesTransferred != b.BytesTransferred ||
		a.FilesTotal != b.FilesTotal || a.FilesCopied != b.FilesCopied || a.FilesFailed != b.FilesFailed ||
		a.Backfilled != b.Backfilled || len(a.Drives) != len(b.Drives) || len(a.Errors) != len(b.Errors) {
		return false
	}
	for i := range a.Drives {
		da, db := a.Drives[i], b.Drives[i]
		if da.Key != db.Key || da.Label != db.Label || da.Kind != db.Kind || da.Method != db.Method || da.Dest != db.Dest ||
			!da.StartedAt.Equal(db.StartedAt) || !da.FinishedAt.Equal(db.FinishedAt) ||
			!mhFloatEq(da.DurationSeconds, db.DurationSeconds) || !mhFloatEq(da.CopySeconds, db.CopySeconds) ||
			!mhFloatEq(da.ShadowSeconds, db.ShadowSeconds) || !mhFloatEq(da.VerifySeconds, db.VerifySeconds) ||
			!mhFloatEq(da.LinksSeconds, db.LinksSeconds) || da.BytesTotal != db.BytesTotal ||
			da.BytesRead != db.BytesRead || da.BytesTransferred != db.BytesTransferred ||
			da.ShadowBytes != db.ShadowBytes || da.UsedBytes != db.UsedBytes || da.ShadowStorage != db.ShadowStorage ||
			da.FilesTotal != db.FilesTotal || da.FilesCopied != db.FilesCopied || da.FilesSkipped != db.FilesSkipped ||
			da.FilesFailed != db.FilesFailed || !mhFloatEq(da.RateBps, db.RateBps) ||
			da.Status != db.Status || da.Error != db.Error || da.Note != db.Note {
			return false
		}
	}
	return mhEqualErrors(a.Errors, b.Errors)
}

func mhEqualSyncRunIgnoreBackfill(existing, run mhSyncRun) bool {
	cand := run
	cand.Backfilled = existing.Backfilled
	if existing.Trigger == "backfill" && (run.Trigger == "scheduled" || run.Trigger == "manual" || run.Trigger == "cutover") {
		cand.Trigger = existing.Trigger
	}
	return mhEqualSyncRun(existing, cand)
}

func mhEqualCutoverRun(a, b mhCutoverRun) bool {
	if a.DedupeKey != b.DedupeKey || !a.StartedAt.Equal(b.StartedAt) || !a.FinishedAt.Equal(b.FinishedAt) ||
		!mhFloatEq(a.DurationSeconds, b.DurationSeconds) || a.Status != b.Status || a.Mode != b.Mode ||
		a.Backfilled != b.Backfilled || len(a.Phases) != len(b.Phases) || len(a.Errors) != len(b.Errors) {
		return false
	}
	for i := range a.Phases {
		pa, pb := a.Phases[i], b.Phases[i]
		if pa.ID != pb.ID || pa.Title != pb.Title || pa.EngineStep != pb.EngineStep ||
			!pa.StartedAt.Equal(pb.StartedAt) || !pa.FinishedAt.Equal(pb.FinishedAt) ||
			!mhFloatEq(pa.DurationSeconds, pb.DurationSeconds) || pa.Status != pb.Status || pa.Detail != pb.Detail {
			return false
		}
	}
	return mhEqualErrors(a.Errors, b.Errors)
}

func mhEqualCutoverRunIgnoreBackfill(existing, cut mhCutoverRun) bool {
	cand := cut
	cand.Backfilled = existing.Backfilled
	return mhEqualCutoverRun(existing, cand)
}

func mhEqualErrors(a, b []mhError) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].At.Equal(b[i].At) || a[i].Scope != b[i].Scope || a[i].Drive != b[i].Drive ||
			a[i].Code != b[i].Code || a[i].Message != b[i].Message || a[i].Detail != b[i].Detail ||
			a[i].FilesCount != b[i].FilesCount || len(a[i].SampleFiles) != len(b[i].SampleFiles) {
			return false
		}
		for j := range a[i].SampleFiles {
			if a[i].SampleFiles[j] != b[i].SampleFiles[j] {
				return false
			}
		}
	}
	return true
}

func mhFloatEq(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func mhCloneFile(f mhFile) mhFile {
	out := f
	out.Migrations = make([]mhMigration, len(f.Migrations))
	for i := range f.Migrations {
		out.Migrations[i] = mhCloneMigration(f.Migrations[i])
	}
	return out
}

func mhCloneMigration(m mhMigration) mhMigration {
	out := m
	out.Drives = append([]mhDriveSummary{}, m.Drives...)
	out.Syncs = make([]mhSyncRun, len(m.Syncs))
	for i := range m.Syncs {
		out.Syncs[i] = mhCloneSyncRun(m.Syncs[i])
	}
	out.Cutovers = make([]mhCutoverRun, len(m.Cutovers))
	for i := range m.Cutovers {
		out.Cutovers[i] = mhCloneCutoverRun(m.Cutovers[i])
	}
	out.AppReady = append([]mhAppReady(nil), m.AppReady...)
	return out
}

func mhCloneSyncRun(s mhSyncRun) mhSyncRun {
	out := s
	out.Drives = append([]mhDriveSync{}, s.Drives...)
	out.Errors = mhCloneErrors(s.Errors)
	return out
}

func mhCloneCutoverRun(c mhCutoverRun) mhCutoverRun {
	out := c
	out.Phases = append([]mhCutoverPhase{}, c.Phases...)
	out.Errors = mhCloneErrors(c.Errors)
	return out
}

func mhCloneErrors(in []mhError) []mhError {
	out := make([]mhError, len(in))
	for i := range in {
		out[i] = in[i]
		if in[i].SampleFiles != nil {
			out[i].SampleFiles = append([]string(nil), in[i].SampleFiles...)
		}
	}
	return out
}
