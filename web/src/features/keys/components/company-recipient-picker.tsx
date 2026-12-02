import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useDebounce } from '@/hooks/use-debounce'
import { api } from '@/lib/api'
import {
  requireServerSuccess,
  getServerErrorMessage,
} from '@/lib/server-error-message'

type Selection = { name: string; pageNum: number; pageSize: number }
export type Recipient = { id: string; name: string; selection?: Selection }
type EmployeePage = {
  records: { userId: string; name: string }[]
  total: number
  pageNum: number
  pageSize: number
}

export function CompanyRecipientPicker(props: {
  actorId: number
  onSelect: (recipient: Recipient) => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const [input, setInput] = useState('')
  const [pageNum, setPageNum] = useState(1)
  const term = useDebounce(input.trim(), 250)
  const ready = term !== '' && term === input.trim()
  const selection = { name: term, pageNum, pageSize: 20 }
  const query = useQuery({
    queryKey: ['company-key-recipients', props.actorId, selection],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.post<{ success: boolean; data: EmployeePage }>(
            '/api/company/key-issues/recipients',
            selection,
            { signal }
          )
        ).data
      ).data,
    enabled: ready,
    retry: false,
    gcTime: 0,
  })
  const page = ready && !query.isError ? query.data : undefined
  return (
    <div className='space-y-3'>
      <Label htmlFor='company-recipient-search'>{t('Recipient')}</Label>
      <Input
        autoFocus
        id='company-recipient-search'
        value={input}
        placeholder={t('Filter by name...')}
        onChange={(e) => {
          setInput(Array.from(e.target.value).slice(0, 255).join(''))
          setPageNum(1)
        }}
      />
      {ready && query.isFetching && <p role='status'>{t('Loading...')}</p>}
      {ready && query.isError && (
        <div role='alert'>
          {getServerErrorMessage(query.error)}{' '}
          <Button
            type='button'
            variant='outline'
            onClick={() => void query.refetch()}
          >
            {t('Retry')}
          </Button>
        </div>
      )}
      {page && (
        <>
          {page.records.length === 0 && (
            <p role='status'>{t('No results found')}</p>
          )}
          <ul className='max-h-64 overflow-auto'>
            {page.records.map((employee) => (
              <li key={employee.userId}>
                <Button
                  type='button'
                  variant='ghost'
                  className='w-full justify-between'
                  onClick={() =>
                    props.onSelect({
                      id: employee.userId,
                      name: employee.name,
                      selection,
                    })
                  }
                >
                  <span>{employee.name}</span>
                  <span className='text-muted-foreground'>
                    ID {employee.userId}
                  </span>
                </Button>
              </li>
            ))}
          </ul>
          {(page.pageNum > 1 || page.total > page.pageSize) && (
            <div className='flex gap-2'>
              <Button
                type='button'
                variant='outline'
                disabled={pageNum === 1}
                onClick={() => setPageNum((n) => n - 1)}
              >
                {t('Previous page')}
              </Button>
              <span className='self-center text-sm'>
                {t('Page {{current}} of {{total}}', {
                  current: pageNum,
                  total: Math.max(1, Math.ceil(page.total / page.pageSize)),
                })}
              </span>
              <Button
                type='button'
                variant='outline'
                disabled={pageNum * page.pageSize >= page.total}
                onClick={() => setPageNum((n) => n + 1)}
              >
                {t('Next page')}
              </Button>
            </div>
          )}
        </>
      )}
      <Button type='button' variant='outline' onClick={props.onCancel}>
        {t('Back')}
      </Button>
    </div>
  )
}
