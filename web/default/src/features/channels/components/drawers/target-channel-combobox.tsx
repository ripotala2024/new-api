import { useMemo, useState } from 'react'
import { Check, ChevronsUpDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'

export interface TargetChannelOption {
  id: number
  name: string
}

interface TargetChannelComboboxProps {
  value: number | null | undefined
  onChange: (id: number | null) => void
  options: TargetChannelOption[]
  disabled?: boolean
  placeholder?: string
}

export function TargetChannelCombobox({
  value,
  onChange,
  options,
  disabled,
  placeholder,
}: TargetChannelComboboxProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')

  const selected = options.find((o) => o.id === value)
  const triggerLabel = selected
    ? `${selected.name} (ID: ${selected.id})`
    : (placeholder ?? t('Select target channel'))

  const filteredOptions = useMemo(() => {
    const search = searchValue.trim().toLowerCase()
    if (!search) return options
    const isNumericQuery = /^\d+$/.test(search)
    return options.filter((opt) => {
      const idStr = String(opt.id)
      const nameLower = opt.name.toLowerCase()
      if (isNumericQuery && idStr.startsWith(search)) return true
      if (nameLower.includes(search)) return true
      if (idStr.includes(search)) return true
      return false
    })
  }, [options, searchValue])

  const handleSelect = (id: number) => {
    onChange(id)
    setOpen(false)
    setSearchValue('')
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            role='combobox'
            aria-expanded={open}
            disabled={disabled}
            className='w-full justify-between'
          />
        }
      >
        <span className={cn('truncate', !selected && 'text-muted-foreground')}>
          {triggerLabel}
        </span>
        <ChevronsUpDown className='ml-2 h-4 w-4 shrink-0 opacity-50' />
      </PopoverTrigger>
      <PopoverContent
        className='w-[var(--anchor-width)] min-w-[280px] p-0'
        onWheel={(event) => event.stopPropagation()}
        onTouchMove={(event) => event.stopPropagation()}
        onPointerDown={(event) => event.stopPropagation()}
      >
        <Command shouldFilter={false}>
          <CommandInput
            placeholder={t('Search by name or ID...')}
            value={searchValue}
            onValueChange={setSearchValue}
          />
          <CommandList className='max-h-[320px]'>
            <CommandEmpty>{t('No channel found')}</CommandEmpty>
            <CommandGroup>
              {filteredOptions.map((opt) => (
                <CommandItem
                  key={opt.id}
                  value={String(opt.id)}
                  onSelect={() => handleSelect(opt.id)}
                >
                  <Check
                    className={cn(
                      'mr-2 h-4 w-4',
                      value === opt.id ? 'opacity-100' : 'opacity-0'
                    )}
                  />
                  <span className='truncate'>
                    {opt.name}{' '}
                    <span className='text-muted-foreground'>
                      (ID: {opt.id})
                    </span>
                  </span>
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
