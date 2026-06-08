import { useEffect, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { type UpstreamStation, balanceApi } from '../../api/balanceApi';

interface ThresholdEditModalProps {
  station: UpstreamStation;
  onClose: () => void;
}

export function ThresholdEditModal({ station, onClose }: ThresholdEditModalProps) {
  const [sufficientMin, setSufficientMin] = useState(
    station.threshold?.sufficient_min || 100
  );
  const [warningMin, setWarningMin] = useState(
    station.threshold?.warning_min || 50
  );
  const [error, setError] = useState('');

  const queryClient = useQueryClient();
  const currentBalance = station.latest_balance?.balance;

  useEffect(() => {
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };

    window.addEventListener('keydown', handleKey);
    return () => window.removeEventListener('keydown', handleKey);
  }, [onClose]);

  useEffect(() => {
    const previousFocus = document.activeElement as HTMLElement | null;
    return () => previousFocus?.focus();
  }, []);

  const mutation = useMutation({
    mutationFn: () => balanceApi.updateThreshold(station.id, {
      sufficient_min: sufficientMin,
      warning_min: warningMin,
    }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['balance-stations'] });
      onClose();
    },
    onError: (err: Error) => {
      setError(err.message || '更新失败');
    },
  });

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError('');

    if (warningMin >= sufficientMin) {
      setError('预警阈值必须小于充足阈值');
      return;
    }

    mutation.mutate();
  };

  const previewStatus = (balance: number) => {
    if (balance >= sufficientMin) return '充足';
    if (balance >= warningMin) return '预警';
    return '不足';
  };

  return (
    <div className="modal-overlay" onClick={onClose}>
      <div
        className="modal-content"
        role="dialog"
        aria-modal="true"
        aria-labelledby="threshold-modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 id="threshold-modal-title">配置阈值 - {station.name}</h2>
          <button className="modal-close" onClick={onClose}>✕</button>
        </div>

        <form onSubmit={handleSubmit}>
          <div className="modal-body">
            <div className="form-field">
              <label>充足阈值 (USD)</label>
              <input
                type="number"
                step="0.01"
                value={sufficientMin}
                onChange={(e) => setSufficientMin(parseFloat(e.target.value))}
                required
              />
              <small className="helper-text">余额 ≥ 此值时显示为"充足"</small>
            </div>

            <div className="form-field">
              <label>预警阈值 (USD)</label>
              <input
                type="number"
                step="0.01"
                value={warningMin}
                onChange={(e) => setWarningMin(parseFloat(e.target.value))}
                required
              />
              <small className="helper-text">
                余额 ≥ 此值且 &lt; 充足阈值时显示为"预警"
              </small>
            </div>

            {currentBalance != null && (
              <div className="info-box">
                <strong>当前余额:</strong> ${currentBalance.toFixed(2)}
                <br />
                <strong>新状态预览:</strong>{' '}
                {previewStatus(currentBalance)}
              </div>
            )}

            {error && <div className="error-box">{error}</div>}
          </div>

          <div className="modal-actions">
            <button type="button" className="btn btn-secondary" onClick={onClose}>
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={mutation.isPending}
            >
              {mutation.isPending ? '保存中...' : '保存'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
