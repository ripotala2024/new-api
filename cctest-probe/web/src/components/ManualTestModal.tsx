import { Button, Image, Modal, Tag } from 'antd';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../lib/testing-i18n';
import type { ManualTestView } from '../lib/types';

/**
 * 人工实测结果查看弹窗。双角色共用。
 *
 * 为什么图在弹窗里而不是常驻卡面：
 *  1. 卡片是等高网格（.model-grid 默认 stretch），一张卡多出一块会把同行
 *     其他卡一起撑高，而配过人工实测的只有个位数到几十条；
 *  2. 常驻 <img> 意味着每个访客打开看板就要下载全部原图（上限 5 MiB/张），
 *     而嵌入页还每 5 分钟自刷一次；
 *  3. 主力用法是「多道题拼成长图」，这种图在缩略图里恰恰看不出内容。
 */
export default function ManualTestModal({
  model,
  view,
  open,
  onClose,
  onEdit,
}: {
  model: string;
  view: ManualTestView;
  open: boolean;
  onClose: () => void;
  /** 管理员才传。点了就关掉本弹窗并打开编辑表单。 */
  onEdit?: () => void;
}) {
  const { t } = useTranslation(undefined, { i18n: testingI18n });

  return (
    <Modal
      open={open}
      onCancel={onClose}
      title={t('Manual test of model', { model })}
      width={760}
      // destroyOnClose 不可省：不设它等于页面加载时就把所有原图预拉一遍，
      // 而把图放进弹窗避开的正是这件事。
      destroyOnClose
      footer={
        onEdit ? (
          <Button type="primary" onClick={onEdit}>
            编辑
          </Button>
        ) : null
      }
    >
      <div className="manual-modal-meta">
        {/* 结论完整显示，不省略：弹窗的宽度就是为了让它放得下。 */}
        {view.conclusion ? (
          <p className="manual-modal-conclusion">{view.conclusion}</p>
        ) : (
          <p className="manual-modal-conclusion muted">{t('Manual test no conclusion')}</p>
        )}
        <div className="manual-modal-sub">
          <span className="muted">{t('Manual test date', { date: view.tested_on })}</span>
          {/* 管理员专属：public_visible 只对他们下发。配了但没开要能看出来。 */}
          {view.public_visible === false && (
            <Tag title={t('Manual test not public help')}>{t('Manual test not public')}</Tag>
          )}
        </div>
      </div>

      {/* max-height + 纵向滚动而非按比例缩放：长图是主力用例，
          整张缩进视口就什么都看不清了。要放大看细节用 Image 自带的 preview。 */}
      <div className="manual-modal-shot">
        <Image
          src={view.image_url}
          alt={t('Manual test screenshot', { model })}
          width="100%"
          preview={{ mask: null }}
        />
      </div>
    </Modal>
  );
}
