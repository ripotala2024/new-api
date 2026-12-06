package qiniuvideo

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQiniuSettlementUsesPersistedTaskCharge(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     model.TaskStatus
		reserved   int
		perCall    bool
		actual     int
		quota      int
		want       int
		wantCapped bool
	}{
		{"over-reservation refund", model.TaskStatusSuccess, 8, false, 4, 120_000, 60_000, false},
		{"under-reservation debit", model.TaskStatusSuccess, 4, false, 6, 60_000, 90_000, false},
		{"historical per-call flag", model.TaskStatusSuccess, 8, true, 4, 120_000, 0, false},
		{"missing reservation", model.TaskStatusSuccess, 0, false, 8, 60_000, 0, false},
		{"missing actual duration", model.TaskStatusSuccess, 4, false, 0, 60_000, 0, false},
		{"invalid actual duration", model.TaskStatusSuccess, 4, false, 86400, 60_000, 0, false},
		{"failure handled separately", model.TaskStatusFailure, 4, false, 8, 60_000, 0, false},
		{"out of range charge", model.TaskStatusSuccess, 4, false, 8, common.MaxQuota - 1, common.MaxQuota, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var privateData model.TaskPrivateData
			require.NoError(t, privateData.Scan(fmt.Sprintf(`{"billing_context":{"other_ratios":{"seconds":%d,"tier":1.25},"per_call_billing":%t,"model_price":0.08,"group_ratio":1.2}}`, tc.reserved, tc.perCall)))
			task := &model.Task{
				Platform:    "659",
				Status:      tc.status,
				Quota:       tc.quota,
				PrivateData: privateData,
				Data:        []byte(fmt.Sprintf(`{"video":{"url":"https://qiniu-result.invalid/video.mp4","duration":%d}}`, tc.actual)),
			}
			adjusted, clamp := (&TaskAdaptor{}).AdjustBillingOnCompleteChecked(task, nil)
			assert.Equal(t, tc.want, adjusted)
			if tc.wantCapped {
				require.NotNil(t, clamp)
				assert.Equal(t, common.QuotaClampOverflow, clamp.Kind)
				assert.Equal(t, common.MaxQuota, clamp.Clamped)
			} else {
				assert.Nil(t, clamp)
			}
		})
	}
}
