import { useMemo, useState } from 'react'
import { useQuery, keepPreviousData } from '@tanstack/react-query'
import { Check, ChevronsUpDown, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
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
import { useDebounce } from '@/hooks'
import { getChannels, searchChannels } from '@/features/channels/api'
import type { Channel } from '@/features/channels/types'

type TokenChannelComboboxProps = {
  /** 0 表示未选 */
  value: number
  onValueChange: (id: number, channel?: Channel) => void
  disabled?: boolean
  /** 给外部一个回退展示用的 hint（编辑态下后端可能只下发 id） */
  fallbackName?: string
}

const PAGE_SIZE = 50

function StatusBadge({ status }: { status: number }) {
  const { t } = useTranslation()
  if (status === 1) {
    return (
      <Badge
        variant='outline'
        className='border-emerald-200 bg-emerald-50 text-emerald-700 text-[10px] dark:border-emerald-900/60 dark:bg-emerald-950/40 dark:text-emerald-300'
      >
        {t('Enabled', { defaultValue: '已启用' })}
      </Badge>
    )
  }
  return (
    <Badge
      variant='outline'
      className='border-rose-200 bg-rose-50 text-rose-700 text-[10px] dark:border-rose-900/60 dark:bg-rose-950/40 dark:text-rose-300'
    >
      {t('Disabled', { defaultValue: '已禁用' })}
    </Badge>
  )
}

export function TokenChannelCombobox({
  value,
  onValueChange,
  disabled,
  fallbackName,
}: TokenChannelComboboxProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')
  const debounced = useDebounce(searchValue, 300)
  const keyword = debounced.trim()

  const query = useQuery({
    queryKey: ['token-channel-combobox', keyword],
    queryFn: async () => {
      if (keyword) {
        const res = await searchChannels({
          keyword,
          p: 1,
          page_size: PAGE_SIZE,
        })
        return res.data?.items ?? []
      }
      const res = await getChannels({ p: 1, page_size: PAGE_SIZE })
      return res.data?.items ?? []
    },
    enabled: open,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  })

  const options = query.data ?? []
  const selected = useMemo(
    () => options.find((c) => c.id === value),
    [options, value]
  )

  const triggerLabel = useMemo(() => {
    if (!value) return t('Select a channel', { defaultValue: '选择渠道' })
    if (selected) return `#${selected.id} ${selected.name}`
    if (fallbackName) return `#${value} ${fallbackName}`
    return `#${value}`
  }, [value, selected, fallbackName, t])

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
            className='border-input bg-muted/40 hover:bg-muted/55 hover:text-foreground active:bg-background data-popup-open:border-ring data-popup-open:bg-background data-popup-open:ring-ring/20 h-auto min-h-12 w-full justify-between gap-2 rounded-lg px-3 py-2 text-start shadow-none transition-[background-color,border-color,box-shadow] duration-150 data-popup-open:ring-[3px]'
          />
        }
      >
        <span className='flex min-w-0 flex-1 items-center gap-2'>
          <span className='block min-w-0 flex-1 truncate font-medium'>
            {triggerLabel}
          </span>
          {selected && <StatusBadge status={selected.status} />}
        </span>
        <ChevronsUpDown className='h-4 w-4 shrink-0 opacity-50' />
      </PopoverTrigger>
      <PopoverContent
        className='data-closed:zoom-out-100 data-open:zoom-in-100 data-[side=bottom]:slide-in-from-top-0 data-[side=top]:slide-in-from-bottom-0 w-[var(--anchor-width)] overflow-hidden rounded-xl p-0 shadow-lg data-closed:duration-75 data-open:duration-100'
        onWheel={(event) => event.stopPropagation()}
        onTouchMove={(event) => event.stopPropagation()}
        onPointerDown={(event) => event.stopPropagation()}
      >
        <Command shouldFilter={false}>
          <CommandInput
            placeholder={t('Search channel by name or id...', {
              defaultValue: '按 ID 或名称搜索...',
            })}
            value={searchValue}
            onValueChange={setSearchValue}
          />
          <CommandList className='max-h-[360px]'>
            {query.isFetching && (
              <div className='text-muted-foreground flex items-center gap-2 px-3 py-2 text-xs'>
                <Loader2 className='h-3.5 w-3.5 animate-spin' />
                {t('Loading...', { defaultValue: '加载中...' })}
              </div>
            )}
            <CommandEmpty>
              {t('No channel found.', { defaultValue: '未找到渠道。' })}
            </CommandEmpty>
            {value > 0 && (
              <CommandGroup>
                <CommandItem
                  value='__clear__'
                  onSelect={() => {
                    onValueChange(0, undefined)
                    setOpen(false)
                  }}
                  className='text-muted-foreground rounded-lg px-3 py-2 text-xs'
                >
                  {t('Clear selection', { defaultValue: '清除选择' })}
                </CommandItem>
              </CommandGroup>
            )}
            <CommandGroup>
              {options.map((channel) => (
                <CommandItem
                  key={channel.id}
                  value={`${channel.id} ${channel.name}`}
                  onSelect={() => {
                    onValueChange(channel.id, channel)
                    setOpen(false)
                    setSearchValue('')
                  }}
                  className='data-[selected=true]:bg-muted items-start gap-3 rounded-lg px-3 py-2 transition-colors'
                >
                  <Check
                    className={cn(
                      'mt-0.5 h-4 w-4',
                      value === channel.id ? 'opacity-100' : 'opacity-0'
                    )}
                  />
                  <span className='min-w-0 flex-1'>
                    <span className='block truncate text-sm font-medium'>
                      #{channel.id} {channel.name}
                    </span>
                    {channel.tag && (
                      <span className='text-muted-foreground block truncate text-xs'>
                        {channel.tag}
                      </span>
                    )}
                  </span>
                  <StatusBadge status={channel.status} />
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
