package runners

import (
	"time"

	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
)

type Job struct {
	protocol.Receipt  `gorm:"embedded"`
	CommandFull       []byte     `gorm:"type:bytea" json:"-"`
	StdoutFull        []byte     `gorm:"type:bytea" json:"-"`
	StderrFull        []byte     `gorm:"type:bytea" json:"-"`
	TenantID          string     `gorm:"not null" json:"-"`
	ActionScope       []string   `gorm:"serializer:json;type:jsonb" json:"-"`
	PayloadCipher     string     `json:"-"`
	PendingCipher     string     `json:"-"`
	LeaseOwner        string     `json:"-"`
	LeaseID           string     `json:"-"`
	LeaseExpiresAt    *time.Time `json:"-"`
	LastSequence      int64      `json:"-"`
	OutputBytes       int        `json:"-"`
	EventSequence     int64      `json:"-"`
	ForwardedSequence int64      `json:"-"`
}

func (Job) TableName() string { return "sandbox_jobs" }

type JobEvent struct {
	ID              string `gorm:"primaryKey"`
	TenantID        string `gorm:"not null" json:"-"`
	JobID           string
	Sequence        int64
	Stream          string
	Data            string
	Status          string
	Summary         string
	FailureCategory string
	CreatedAt       time.Time
}

func (JobEvent) TableName() string { return "sandbox_job_events" }
