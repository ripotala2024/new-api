import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const PLACEHOLDER = JSON.stringify(
  {
    'gemini-2.5-pro': {
      model: 'gemini-2.5-pro',
      tiers: [
        {
          min_input_tokens: 0,
          max_input_tokens: 32000,
          input_ratio: 1,
          output_ratio: 1,
        },
        {
          min_input_tokens: 32001,
          max_input_tokens: 200000,
          input_ratio: 2,
          output_ratio: 2,
        },
        {
          min_input_tokens: 200001,
          max_input_tokens: -1,
          input_ratio: 4,
          output_ratio: 4,
        },
      ],
    },
  },
  null,
  2
)

interface DynamicPricingCardProps {
  defaultValue?: string
}

export function DynamicPricingCard({
  defaultValue = '',
}: DynamicPricingCardProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [value, setValue] = useState(() => formatJson(defaultValue))

  useEffect(() => {
    setValue(formatJson(defaultValue))
  }, [defaultValue])

  async function handleSave() {
    try {
      if (value.trim()) JSON.parse(value)
    } catch {
      return
    }
    await updateOption.mutateAsync({ key: 'DynamicPricing', value })
  }

  return (
    <SettingsSection title={t('Dynamic Pricing')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Configure tiered pricing rules based on input token count. Use -1 for max_input_tokens to indicate no upper limit.'
        )}
      </p>
      <Textarea
        value={value}
        onChange={(e) => setValue(e.target.value)}
        placeholder={PLACEHOLDER}
        className='font-mono text-sm min-h-[400px]'
      />
      <Button onClick={handleSave} disabled={updateOption.isPending}>
        {updateOption.isPending ? t('Saving...') : t('Save Changes')}
      </Button>
    </SettingsSection>
  )
}

function formatJson(raw: string): string {
  const trimmed = (raw ?? '').toString().trim()
  if (!trimmed) return ''
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2)
  } catch {
    return trimmed
  }
}
