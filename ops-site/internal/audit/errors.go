package audit

import "errors"

var (
	ErrActionFormatInvalid = errors.New("audit: action must match <resource>.<verb> (e.g. channel.disable)")
	ErrEntryActorNil       = errors.New("audit: entry.Actor must not be nil")
	ErrEntryActionEmpty    = errors.New("audit: entry.Action must not be empty")
)
