import { useState } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Btn, Input } from '../../components/ui'
import { describeError, sendJSON } from '../../lib/api'
import { useSubmitting } from '../../lib/useRemote'
import { API, READONLY_TITLE } from './common'
import type { MonitorTarget } from './types'

// 监控配置（阈值 + 告警联系人）。表单弹窗：遮罩与 ESC 不关闭，只能点「取消」或右上角关闭键（铁律 12）。
// 只读账号可以打开查看，「保存」禁用。前后端都不校验阈值范围，与旧页一致。
export function ConfigModal({
  target,
  canWrite,
  onClose,
  onSaved,
}: {
  target: MonitorTarget
  canWrite: boolean
  onClose: () => void
  onSaved: () => void
}) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [threshold, setThreshold] = useState(String(target.threshold || 0))
  const [contactType, setContactType] = useState(target.contact_type || '')
  const [contact, setContact] = useState(target.contact || '')
  const [invoiceType, setInvoiceType] = useState(target.invoice_type || '')

  async function save() {
    await submit.run(async () => {
      try {
        await sendJSON('PUT', `${API}/monitor/config/${target.id}`, {
          threshold: Number.parseFloat(threshold) || 0,
          contact_type: contactType.trim(),
          contact: contact.trim(),
          invoice_type: invoiceType.trim(),
        })
        feedback.toast('已保存')
        onSaved()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`保存失败：${message}`, { type: 'err' })
      }
    })
  }

  return (
    <Modal
      title={`监控配置：${target.name}`}
      onClose={onClose}
      size="sm"
      footer={
        <>
          <Btn onClick={onClose}>取消</Btn>
          <Btn variant="primary" disabled={!canWrite || submit.busy} title={canWrite ? undefined : READONLY_TITLE} onClick={() => void save()}>
            {submit.busy ? '保存中…' : '保存'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <Input label="告警阈值" type="number" step={0.01} value={threshold} onChange={setThreshold} hint="余额低于此值钉钉通知；0=不告警" />
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Input label="联系方式" placeholder="如：微信" value={contactType} onChange={setContactType} />
          <Input label="联系人" placeholder="如：wxid_xxx" value={contact} onChange={setContact} />
        </div>
        <Input label="开票方式" placeholder="如：在线" value={invoiceType} onChange={setInvoiceType} />
      </div>
    </Modal>
  )
}
