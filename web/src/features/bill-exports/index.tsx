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
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { BillExportForm } from './components/bill-export-form'
import { BillExportHistory } from './components/bill-export-history'
import { useBillExports } from './hooks'

export function BillExports() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const sid = useAuthStore((state) => state.auth.session?.sid)
  if (!user || user.role < ROLE.ADMIN || !sid) {
    return <p role='alert'>{t('You do not have permission to perform this action.')}</p>
  }
  return <BillExportsPage key={user.id + ':' + sid + ':' + user.role} />
}

function BillExportsPage() {
  const { t } = useTranslation()
  const bills = useBillExports()

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Bills')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={bills.isFetching}
          onClick={() => void bills.refetch()}
        >
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='mx-auto grid w-full max-w-6xl gap-6'>
          <section className='bg-card grid gap-4 rounded-xl border p-4'>
            <div>
              <h2 className='text-sm font-semibold'>{t('Create bill')}</h2>
              <p className='text-muted-foreground mt-1 text-xs'>
                {t('Create a snapshot for the selected Beijing calendar period.')}
              </p>
            </div>
            {bills.isError ? (
              <div className='grid justify-items-start gap-3' role='alert'>
                <p className='text-destructive text-sm'>
                  {t('Failed to load bills')}
                </p>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => void bills.refetch()}
                >
                  {t('Retry')}
                </Button>
              </div>
            ) : bills.data ? (
              <BillExportForm list={bills.data} />
            ) : (
              <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
            )}
          </section>

          <section className='grid gap-3'>
            <h2 className='text-sm font-semibold'>{t('Bill history')}</h2>
            <BillExportHistory
              bills={bills.data?.items ?? []}
              loading={bills.isLoading}
              enabled={bills.data?.enabled === true && !bills.isError}
            />
          </section>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
