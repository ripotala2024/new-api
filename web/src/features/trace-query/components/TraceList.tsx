import React from 'react';
import type { TraceRecord } from '../types';
import TraceDetail from './TraceDetail';
import { downloadTraceFile } from '../api';

interface TraceListProps {
  traces: TraceRecord[];
}

const TraceList: React.FC<TraceListProps> = ({ traces }) => {
  const [expandedIndex, setExpandedIndex] = React.useState<number | null>(null);

  const toggleExpand = (index: number) => {
    setExpandedIndex(expandedIndex === index ? null : index);
  };

  const [downloadError, setDownloadError] = React.useState<string | null>(null);

  // 对象键只能来自后端：新路径含令牌名称与月份目录，前端两者都不掌握。
  // 早前这里按 traces/token_{id}/session_{sid}.jsonl 拼接，token_ 前缀是
  // 写入侧从未产出过的格式，下载因此恒定失败。
  //
  // 不能用 window.open：那是一次新的导航请求，带不上内存里的
  // Authorization 头，后端 UserAuth 会直接 401。改为取 blob 再触发下载。
  const handleDownload = async (trace: TraceRecord) => {
    if (!trace.object_key) {
      return;
    }
    setDownloadError(null);
    try {
      await downloadTraceFile(trace.object_key);
    } catch {
      // 失败必须可见：静默失败时按钮点下去毫无反应，使用者无法判断是
      // 权限、对象已过期还是 OSS 没配。
      setDownloadError(trace.object_key);
    }
  };

  return (
    <div className="trace-list">
      <h2>Traces ({traces.length} records)</h2>

      {downloadError && (
        <p className="trace-download-error" role="alert">
          Download failed for {downloadError}. Check your permissions and
          whether trace storage is configured.
        </p>
      )}

      <div className="trace-items">
        {traces.map((trace, index) => (
          <div key={trace.flow_id || index} className="trace-item">
            <div
              className="trace-header"
              onClick={() => toggleExpand(index)}
            >
              <span className="trace-time">{trace.timestamp}</span>
              <span className="trace-model">
                {trace.request?.model || 'Unknown Model'}
              </span>
              {typeof trace.status === 'number' && (
                <span
                  className={`trace-status ${trace.status >= 400 ? 'trace-status-error' : 'trace-status-ok'}`}
                >
                  {trace.status}
                </span>
              )}
              <span className="trace-duration">{trace.duration.toFixed(2)}s</span>
              {trace.token_name && (
                <span className="trace-token-name">{trace.token_name}</span>
              )}
              {trace.token_key && (
                <span className="trace-token-key">{trace.token_key}</span>
              )}
              <button
                className="trace-download-btn"
                onClick={(e) => {
                  e.stopPropagation();
                  handleDownload(trace);
                }}
                disabled={!trace.object_key}
                // 按钮正文是 ⬇ 字符，屏幕阅读器会把它念成「下箭头」之类，
                // 而有正文时 title 不作为可访问名。必须显式给 aria-label。
                aria-label={
                  trace.object_key
                    ? 'Download raw trace file'
                    : 'Source object unavailable for this record'
                }
                title={
                  trace.object_key
                    ? 'Download raw trace file'
                    : 'Source object unavailable for this record'
                }
              >
                <span aria-hidden='true'>⬇</span>
              </button>
              <span className="trace-toggle">
                {expandedIndex === index ? '▼' : '▶'}
              </span>
            </div>

            {expandedIndex === index && (
              <TraceDetail trace={trace} />
            )}
          </div>
        ))}
      </div>
    </div>
  );
};

export default TraceList;
