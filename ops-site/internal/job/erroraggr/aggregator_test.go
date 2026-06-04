package erroraggr

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAlignToWindow(t *testing.T) {
	tests := []struct {
		name     string
		input    time.Time
		expected time.Time
	}{
		{
			name:     "align 10:03:47 to 10:00:00",
			input:    time.Date(2026, 6, 4, 10, 3, 47, 0, time.UTC),
			expected: time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
		},
		{
			name:     "align 10:07:12 to 10:05:00",
			input:    time.Date(2026, 6, 4, 10, 7, 12, 0, time.UTC),
			expected: time.Date(2026, 6, 4, 10, 5, 0, 0, time.UTC),
		},
		{
			name:     "already aligned",
			input:    time.Date(2026, 6, 4, 10, 5, 0, 0, time.UTC),
			expected: time.Date(2026, 6, 4, 10, 5, 0, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AlignToWindow(tt.input, 5)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestAggregate(t *testing.T) {
	tests := []struct {
		name     string
		input    []RawError
		expected []AggregatedError
	}{
		{
			name: "same window and error code aggregation",
			input: []RawError{
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Sample:    "connection timeout",
					Source:    "openai",
				},
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 4, 30, 0, time.UTC),
					Sample:    "gateway timeout",
					Source:    "openai",
				},
				{
					ChannelID: 1,
					ErrorCode: "auth_failed",
					Timestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Sample:    "invalid api key",
					Source:    "openai",
				},
			},
			expected: []AggregatedError{
				{
					ChannelID:       1,
					ErrorCode:       "timeout",
					WindowStart:     time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
					Count:           2,
					LatestSample:    "gateway timeout",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 4, 30, 0, time.UTC),
					Source:          "openai",
				},
				{
					ChannelID:       1,
					ErrorCode:       "auth_failed",
					WindowStart:     time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
					Count:           1,
					LatestSample:    "invalid api key",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Source:          "openai",
				},
			},
		},
		{
			name: "different windows",
			input: []RawError{
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Sample:    "error1",
					Source:    "openai",
				},
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 7, 0, 0, time.UTC),
					Sample:    "error2",
					Source:    "openai",
				},
			},
			expected: []AggregatedError{
				{
					ChannelID:       1,
					ErrorCode:       "timeout",
					WindowStart:     time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
					Count:           1,
					LatestSample:    "error1",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Source:          "openai",
				},
				{
					ChannelID:       1,
					ErrorCode:       "timeout",
					WindowStart:     time.Date(2026, 6, 4, 10, 5, 0, 0, time.UTC),
					Count:           1,
					LatestSample:    "error2",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 7, 0, 0, time.UTC),
					Source:          "openai",
				},
			},
		},
		{
			name:     "empty input",
			input:    []RawError{},
			expected: []AggregatedError{},
		},
		{
			name: "different sources",
			input: []RawError{
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Sample:    "error1",
					Source:    "openai",
				},
				{
					ChannelID: 1,
					ErrorCode: "timeout",
					Timestamp: time.Date(2026, 6, 4, 10, 3, 30, 0, time.UTC),
					Sample:    "error2",
					Source:    "claude",
				},
			},
			expected: []AggregatedError{
				{
					ChannelID:       1,
					ErrorCode:       "timeout",
					WindowStart:     time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
					Count:           1,
					LatestSample:    "error2",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 3, 30, 0, time.UTC),
					Source:          "claude",
				},
				{
					ChannelID:       1,
					ErrorCode:       "timeout",
					WindowStart:     time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC),
					Count:           1,
					LatestSample:    "error1",
					LatestTimestamp: time.Date(2026, 6, 4, 10, 3, 0, 0, time.UTC),
					Source:          "openai",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Aggregate(tt.input, 5)
			assert.ElementsMatch(t, tt.expected, result)
		})
	}
}
