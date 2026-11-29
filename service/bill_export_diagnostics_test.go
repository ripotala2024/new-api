package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

type billTestQueryCanceled struct{ error }

func (billTestQueryCanceled) SQLState() string { return "57014" }

func TestBillExportLogErrorRedactsUnderlyingDetails(t *testing.T) {
	const private = "private-value-not-for-export-logs"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"batch deadline", fmt.Errorf("%s: %w", private, context.DeadlineExceeded), "cause=deadline_exceeded"},
		{"postgres query canceled", billTestQueryCanceled{errors.New(private)}, `sqlstate="57014"`},
		{"storage write", &os.PathError{Op: "write", Path: private, Err: syscall.EIO}, "cause=os_error"},
		{"unclassified", errors.New(private), "cause=unexpected_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := billExportErrorFields(tc.err)
			assert.Contains(t, fields, tc.want)
			assert.NotContains(t, fields, private)
		})
	}
}
