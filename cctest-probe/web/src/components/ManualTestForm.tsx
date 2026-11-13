import { UploadOutlined } from '@ant-design/icons';
import {
  Button,
  DatePicker,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Switch,
  Upload,
  message,
} from 'antd';
import type { UploadFile } from 'antd/es/upload/interface';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useState } from 'react';
import { deleteManualTest, saveManualTest } from '../lib/api';
import type { ManualTestView } from '../lib/types';

/** 结论上限。与后端的 maxConclusionRunes 一致，按字符数计。 */
const CONCLUSION_MAX = 120;

/**
 * 人工实测结果的上传/编辑表单。仅管理员。
 *
 * 创建与更新共用一个后端端点：没选新图时不附 image 字段，服务端据此走
 * 「只改元数据」分支。
 */
export default function ManualTestForm({
  tierID,
  model,
  current,
  open,
  onClose,
  onSaved,
}: {
  tierID: string;
  model: string;
  /** 已有记录时传入，用于预填与显示当前图。 */
  current?: ManualTestView;
  open: boolean;
  onClose: () => void;
  /** 保存或删除成功后调用，调用方据此刷新数据。 */
  onSaved: () => void;
}) {
  const [conclusion, setConclusion] = useState('');
  const [testedOn, setTestedOn] = useState<Dayjs | null>(dayjs());
  const [publicVisible, setPublicVisible] = useState(false);
  // null 表示没填分数。与 0 必须分开：0 分是合法取值。
  const [score, setScore] = useState<number | null>(null);
  const [fileList, setFileList] = useState<UploadFile[]>([]);
  const [saving, setSaving] = useState(false);

  // 每次打开都按当前记录重置。不这么做的话，上一次打开留下的输入会串到
  // 另一个模型的表单里——而两个模型的结论混淆是看不出来的。
  useEffect(() => {
    if (!open) return;
    setConclusion(current?.conclusion ?? '');
    setTestedOn(current?.tested_on ? dayjs(current.tested_on) : dayjs());
    // 新建默认不对外：草稿图直接上公开面不可逆，多拨一次开关是可逆的。
    setPublicVisible(current?.public_visible ?? false);
    // ?? 而非 ||：current.score 为 0 时 || 会错误地回落到 null（显示成未填）。
    setScore(current?.score ?? null);
    setFileList([]);
  }, [open, current]);

  const handleSave = async () => {
    if (!testedOn) {
      message.error('请选择实测日期');
      return;
    }
    const picked = fileList[0]?.originFileObj;
    if (!current && !picked) {
      message.error('首次配置需要上传截图');
      return;
    }

    const form = new FormData();
    form.set('tier', tierID);
    form.set('model', model);
    form.set('conclusion', conclusion);
    form.set('tested_on', testedOn.format('YYYY-MM-DD'));
    form.set('public_visible', String(publicVisible));
    // 分数恒附字段：空串对后端是「清空」，这正是清掉输入框后该发生的事。
    // 省略字段会让后端保持原值，于是分数删不掉。
    form.set('score', score === null ? '' : String(score));
    // 没选新图就不附 image：后端据此保留原图只改文本与开关。
    if (picked) form.set('image', picked);

    setSaving(true);
    try {
      await saveManualTest(form);
      message.success('已保存');
      onSaved();
      onClose();
    } catch (e) {
      // 后端的 400/413 文案已经是中文且可读，直接呈现。
      message.error(e instanceof Error ? e.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async () => {
    setSaving(true);
    try {
      await deleteManualTest(tierID, model);
      message.success('已删除');
      onSaved();
      onClose();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '删除失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onCancel={onClose}
      title={`${model} · 人工实测`}
      width={560}
      destroyOnClose
      footer={
        <div className="manual-form-footer">
          {current && (
            <Popconfirm
              title="删除这条人工实测结果"
              description="截图与结论会一起删掉，不可恢复。"
              okText="删除"
              cancelText="取消"
              okButtonProps={{ danger: true }}
              onConfirm={() => void handleDelete()}
            >
              <Button danger disabled={saving}>
                删除
              </Button>
            </Popconfirm>
          )}
          <span className="spacer" />
          <Button onClick={onClose} disabled={saving}>
            取消
          </Button>
          <Button type="primary" loading={saving} onClick={() => void handleSave()}>
            保存
          </Button>
        </div>
      }
    >
      <div className="manual-form-field">
        <label>截图</label>
        <Upload
          accept=".png,.jpg,.jpeg,.webp"
          maxCount={1}
          fileList={fileList}
          // 返回 false 自己管文件：antd 的自动上传会用它自己的请求格式，
          // 而我们要把图与其余字段放进同一个 FormData 一次提交。
          beforeUpload={() => false}
          onChange={({ fileList: next }) => setFileList(next)}
        >
          <Button icon={<UploadOutlined />}>选择图片</Button>
        </Upload>
        <p className="muted manual-form-hint">
          支持 PNG / JPEG / WebP，不超过 5 MiB。多道题可以拼成一张长图。
          {current && '重新选择将替换当前截图。'}
        </p>
        {current && fileList.length === 0 && (
          <img
            className="manual-form-current"
            src={current.image_url}
            alt={`${model} 当前的人工实测截图`}
          />
        )}
      </div>

      <div className="manual-form-field">
        <label>结论</label>
        <Input
          value={conclusion}
          onChange={(e) => setConclusion(e.target.value)}
          maxLength={CONCLUSION_MAX}
          showCount
          placeholder="一句话说明这次实测的结果（可留空）"
        />
      </div>

      <div className="manual-form-field">
        <label>人工实测分数</label>
        <InputNumber
          value={score}
          onChange={setScore}
          min={0}
          max={100}
          precision={0}
          style={{ width: 160 }}
          placeholder="0-100，可留空"
        />
        <p className="muted manual-form-hint">
          填了就在卡片上显示「该模型人工实测为 {score ?? 'N'} 分」，留空则只显示「人工实测」。
        </p>
      </div>

      <div className="manual-form-field">
        <label>实测日期</label>
        <DatePicker
          value={testedOn}
          onChange={setTestedOn}
          allowClear={false}
          // 未来日期一定是手误，而它会让卡上显示一个还没发生的测试日期。
          disabledDate={(d) => d.isAfter(dayjs(), 'day')}
        />
      </div>

      <div className="manual-form-field manual-form-switch">
        <label>对外展示</label>
        <Switch checked={publicVisible} onChange={setPublicVisible} />
        <span className="muted">关闭时只有管理员能看到这条。</span>
      </div>
    </Modal>
  );
}
