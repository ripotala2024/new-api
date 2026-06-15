package cron

import "errors"

var (
	ErrJobNameDuplicated       = errors.New("cron: job name already registered")
	ErrJobScheduleInvalid      = errors.New("cron: invalid schedule expression")
	ErrJobRunNil               = errors.New("cron: job Run func must not be nil")
	ErrSchedulerNotInited      = errors.New("cron: scheduler not initialized, call Init first")
	ErrSchedulerAlreadyStarted = errors.New("cron: scheduler already started")
)
