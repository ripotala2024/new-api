import { useState } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Btn, ErrorBanner, Input, Textarea } from '../../components/ui'
import { describeError, sendJSON } from '../../lib/api'
import { useSubmitting } from '../../lib/useRemote'
import { MODELTEST_API, READONLY_TITLE } from './types'

export type TemplateModalDraft = {
  id?: number
  title: string
  category: string
  prompt: string
  answer: string
  params: string
  sort: number
}

const DATALIST_ID = 'modeltest-template-category-list'

export function TemplateModal({
  draft,
  categories,
  canWrite,
  onClose,
  onSaved,
}: {
  draft: TemplateModalDraft
  categories: string[]
  canWrite: boolean
  onClose: () => void
  onSaved: (saved: { id?: number; category: string }) => void
}) {
  const feedback = useFeedback()
  const submit = useSubmitting()

  const isEdit = Boolean(draft.id)
  const [name, setName] = useState(draft.title)
  const [category, setCategory] = useState(draft.category)
  const [prompt, setPrompt] = useState(draft.prompt)
  const [expect, setExpect] = useState(draft.answer)
  const [error, setError] = useState('')

  async function handleSave() {
    if (!canWrite) return
    const trimmedName = name.trim()
    const trimmedPrompt = prompt.trim()
    const trimmedCategory = category.trim()
    const trimmedExpect = expect.trim()

    if (!trimmedName || !trimmedPrompt) {
      setError('名称和提示词必填')
      feedback.toast('名称和提示词必填', { type: 'err' })
      return
    }

    await submit.run(async () => {
      setError('')
      try {
        if (isEdit && draft.id) {
          await sendJSON<{ ok?: boolean }>('PUT', `${MODELTEST_API}/templates`, {
            id: draft.id,
            name: trimmedName,
            category: trimmedCategory,
            prompt: trimmedPrompt,
            expect: trimmedExpect,
            params: draft.params,
            sort: draft.sort,
          })
          feedback.toast('已保存', { type: 'ok' })
          onSaved({ id: draft.id, category: trimmedCategory || '自定义' })
        } else {
          const resp = await sendJSON<{ id?: number }>('POST', `${MODELTEST_API}/templates`, {
            name: trimmedName,
            category: trimmedCategory,
            prompt: trimmedPrompt,
            expect: trimmedExpect,
            params: '',
            sort: 0,
          })
          feedback.toast('已保存', { type: 'ok' })
          onSaved({ id: resp?.id, category: trimmedCategory || '自定义' })
        }
      } catch (err) {
        const message = describeError(err)
        if (message) setError(message)
      }
    })
  }

  return (
    <Modal
      mode="form"
      size="md"
      title={isEdit ? '编辑模板' : '新增测试模板'}
      onClose={onClose}
      footer={
        <>
          <Btn onClick={onClose} disabled={submit.busy}>
            取消
          </Btn>
          <Btn
            variant="primary"
            disabled={!canWrite || submit.busy}
            title={canWrite ? undefined : READONLY_TITLE}
            onClick={() => void handleSave()}
          >
            {submit.busy ? '保存中…' : '保存'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <ErrorBanner message={error} onClose={() => setError('')} />
        <Input
          label="名称 *"
          value={name}
          onChange={setName}
          placeholder="模板名称"
          disabled={!canWrite || submit.busy}
        />
        <div>
          <Input
            label="分类"
            value={category}
            onChange={setCategory}
            list={DATALIST_ID}
            placeholder="如：身份核验 / 智力测试 / 自定义"
            hint="留空将默认归入「自定义」分类"
            disabled={!canWrite || submit.busy}
          />
          <datalist id={DATALIST_ID}>
            {categories.map((cat) => (
              <option key={cat} value={cat} />
            ))}
          </datalist>
        </div>
        <Textarea
          label="提示词 *"
          value={prompt}
          onChange={setPrompt}
          rows={5}
          placeholder="提示词内容"
          disabled={!canWrite || submit.busy}
        />
        <Input
          label="期望答案（可选）"
          value={expect}
          onChange={setExpect}
          placeholder="用于自动判分"
          hint="填写后将以精确包含方式自动判定通过/未通过"
          disabled={!canWrite || submit.busy}
        />
      </div>
    </Modal>
  )
}
