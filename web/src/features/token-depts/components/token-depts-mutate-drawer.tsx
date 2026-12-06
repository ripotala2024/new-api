/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { getUserModels } from '@/lib/api'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { createTokenDept, updateTokenDept } from '../api'
import {
  getTokenDeptFormDefaults,
  getTokenDeptFormSchema,
  TOKEN_DEPT_NAME_MAX_LENGTH,
  toTokenDeptPayload,
  type TokenDeptFormValues,
} from '../lib/token-dept-form'
import type { TokenDeptWithCount } from '../types'

type TokenDeptsMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: TokenDeptWithCount | null
}

export function TokenDeptsMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: TokenDeptsMutateDrawerProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isEdit = Boolean(currentRow?.id)

  const form = useForm<TokenDeptFormValues>({
    resolver: zodResolver(getTokenDeptFormSchema(t)),
    defaultValues: getTokenDeptFormDefaults(currentRow),
  })

  // Re-seed on open so a reused drawer never shows the previous row's values.
  useEffect(() => {
    if (open) {
      form.reset(getTokenDeptFormDefaults(currentRow))
    }
  }, [open, currentRow, form])

  const { data: modelsData } = useQuery({
    queryKey: ['user-models'],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: open,
  })
  const models = modelsData?.data ?? []

  const unlimitedQuota = form.watch('unlimited_quota')

  const save = useMutation({
    mutationFn: async (values: TokenDeptFormValues) => {
      const payload = toTokenDeptPayload(values)
      const res =
        isEdit && currentRow
          ? await updateTokenDept({ ...payload, id: currentRow.id })
          : await createTokenDept(payload)
      return requireServerSuccess(res)
    },
    onSuccess: () => {
      toast.success(isEdit ? t('Dept updated') : t('Dept created'))
      void queryClient.invalidateQueries({ queryKey: ['token-depts'] })
      onOpenChange(false)
    },
    onError: (error) => {
      // Surfaces the backend's quota-shrink rejection, which names the amount
      // already allocated to the dept's keys.
      toast.error(getServerErrorMessage(error) || t('Operation failed'))
    },
  })

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-lg')}>
        <SheetHeader className={sideDrawerHeaderClassName()}>
          <SheetTitle className='pr-6 break-all'>
            {isEdit ? t('Edit Dept') : t('Create Dept')}
          </SheetTitle>
          <SheetDescription>
            {t('Group keys into a dept to share one quota budget and model limit.')}
          </SheetDescription>
        </SheetHeader>

        <div className='min-h-0 flex-1 overflow-y-auto'>
          <Form {...form}>
            <form
              id='token-dept-mutate-form'
              className={sideDrawerFormClassName()}
              onSubmit={form.handleSubmit((values) => save.mutate(values))}
            >
              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>{t('Dept Name')}</FormLabel>
                    <FormControl>
                      <Input
                        maxLength={TOKEN_DEPT_NAME_MAX_LENGTH}
                        placeholder={t('Please enter a name')}
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='unlimited_quota'
                render={({ field }) => (
                  <FormItem className='flex items-center justify-between gap-4'>
                    <div className='space-y-1'>
                      <FormLabel>{t('Unlimited Quota')}</FormLabel>
                      <FormDescription>
                        {t('The dept total is not capped; each key keeps its own limit.')}
                      </FormDescription>
                    </div>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                  </FormItem>
                )}
              />

              {!unlimitedQuota && (
                <FormField
                  control={form.control}
                  name='quota_limit_dollars'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel required>{t('Quota Limit')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          step='any'
                          placeholder={t('Please enter a quota')}
                          value={field.value ?? ''}
                          onChange={(e) => {
                            const raw = e.target.value
                            field.onChange(raw === '' ? undefined : Number(raw))
                          }}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Lowering this below the quota already allocated to the dept keys will be rejected.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}

              <FormField
                control={form.control}
                name='model_limits'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Model Limits')}</FormLabel>
                    <FormControl>
                      <MultiSelect
                        options={models.map((m) => ({ label: m, value: m }))}
                        selected={field.value}
                        onChange={field.onChange}
                        placeholder={t('Select models (empty for allow all)')}
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Keys in this dept can only use the intersection of their own models and these.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='enabled'
                render={({ field }) => (
                  <FormItem className='flex items-center justify-between gap-4'>
                    <div className='space-y-1'>
                      <FormLabel>{t('Status')}</FormLabel>
                      <FormDescription>
                        {t('Disabling a dept blocks its keys from being used.')}
                      </FormDescription>
                    </div>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                  </FormItem>
                )}
              />
            </form>
          </Form>
        </div>

        <SheetFooter className={sideDrawerFooterClassName()}>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={save.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='token-dept-mutate-form'
            disabled={save.isPending}
          >
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
