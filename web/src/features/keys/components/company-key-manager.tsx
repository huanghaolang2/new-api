import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableHeader,
  TableHead,
  TableRow,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { api } from '@/lib/api'
import {
  formatQuota,
  parseQuotaFromDollars,
  quotaUnitsToDollars,
} from '@/lib/format'
import {
  requireServerSuccess,
  getServerErrorMessage,
} from '@/lib/server-error-message'

import { quotaInputValid } from '../lib/api-key-form'
import { CompanyKeyQuota } from './company-key-quota'

type Policy = {
  key_id: number
  owner_id: number
  recipient_name: string
  name: string
  model_limits: string
  unlimited_quota: boolean
  remain_quota: number
  revision: number
}
type Detail = { policy: Policy; available_models: string[] }
type Result<T> = { success: boolean; data: T }
const base = '/api/company/key-issues'

export function CompanyKeyManager({ actorId }: { actorId: number }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      title={t('Manage issued API keys')}
      trigger={
        <Button variant='outline' size='sm'>
          {t('Manage issued API keys')}
        </Button>
      }
    >
      {open && <ManagedKeys actorId={actorId} />}
    </Dialog>
  )
}

function ManagedKeys({ actorId }: { actorId: number }) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [editing, setEditing] = useState<number | null>(null)
  const client = useQueryClient()
  const list = useQuery({
    queryKey: ['company-issued-keys', actorId, page],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<Result<{ items: Policy[]; total: number }>>(base, {
            params: { p: page, size: 20 },
            signal,
          })
        ).data
      ).data,
    enabled: editing === null,
  })
  const current = useQuery({
    queryKey: ['company-key-policy', actorId, editing],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<Result<Detail>>(`${base}/managed/${editing}`, {
            signal,
          })
        ).data
      ).data,
    enabled: editing !== null,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  if (editing !== null) {
    if (current.isError) {
      return (
        <>
          <p role='alert'>{getServerErrorMessage(current.error)}</p>
          <Button onClick={() => setEditing(null)}>{t('Back')}</Button>
        </>
      )
    }
    if (!current.data || current.isFetching) {
      return <p role='status'>{t('Loading...')}</p>
    }
    return (
      <PolicyEditor
        key={editing}
        detail={current.data}
        onBack={() => setEditing(null)}
        onSaved={() => {
          void client.invalidateQueries({ queryKey: ['keys'] })
          void client.invalidateQueries({
            queryKey: ['company-issued-keys', actorId],
          })
          client.removeQueries({
            queryKey: ['company-key-policy', actorId, editing],
            exact: true,
          })
          setEditing(null)
        }}
      />
    )
  }
  if (list.isError) {
    return (
      <div role='alert'>
        {getServerErrorMessage(list.error)}{' '}
        <Button onClick={() => void list.refetch()}>{t('Retry')}</Button>
      </div>
    )
  }
  if (!list.data) return <p role='status'>{t('Loading...')}</p>
  const { items, total } = list.data
  return (
    <div className='space-y-3'>
      {items.length === 0 ? (
        <p>{t('No results found')}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('Name')}</TableHead>
              <TableHead>{t('Recipient')}</TableHead>
              <TableHead>{t('Quota')}</TableHead>
              <TableHead>{t('Models')}</TableHead>
              <TableHead>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((row) => (
              <TableRow key={row.key_id}>
                <TableCell>
                  {row.name} · #{row.key_id}
                </TableCell>
                <TableCell>{row.recipient_name}</TableCell>
                <TableCell>
                  {row.unlimited_quota
                    ? t('Unlimited')
                    : formatQuota(row.remain_quota)}
                </TableCell>
                <TableCell
                  className='max-w-48 truncate'
                  title={row.model_limits}
                >
                  {row.model_limits}
                </TableCell>
                <TableCell>
                  <Button
                    variant='outline'
                    size='sm'
                    onClick={() => setEditing(row.key_id)}
                  >
                    {t('Edit')}
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {(page > 1 || total > 20) && (
        <div className='flex gap-2'>
          <Button disabled={page === 1} onClick={() => setPage(page - 1)}>
            {t('Previous page')}
          </Button>
          <Button
            disabled={page * 20 >= total}
            onClick={() => setPage(page + 1)}
          >
            {t('Next page')}
          </Button>
        </div>
      )}
    </div>
  )
}

function PolicyEditor({
  detail,
  onBack,
  onSaved,
}: {
  detail: Detail
  onBack: () => void
  onSaved: () => void
}) {
  const { t } = useTranslation()
  const { policy, available_models: available } = detail
  const oldModels = policy.model_limits.split(',').filter(Boolean)
  const oldQuota = policy.unlimited_quota
    ? null
    : String(quotaUnitsToDollars(policy.remain_quota))
  const [models, setModels] = useState(oldModels)
  const [quota, setQuota] = useState(oldQuota)
  const changedModels =
    JSON.stringify([...models].sort()) !== JSON.stringify(oldModels.sort())
  const changedQuota = quota !== oldQuota
  const valid =
    (changedModels || changedQuota) &&
    (!changedQuota || quotaInputValid(quota)) &&
    (!changedModels ||
      (models.length > 0 && models.every((m) => available.includes(m))))
  const save = useMutation({
    mutationFn: async () =>
      requireServerSuccess(
        (
          await api.patch(`${base}/managed/${policy.key_id}`, {
            revision: policy.revision,
            ...(changedModels ? { models } : {}),
            ...(changedQuota
              ? {
                  remain_quota:
                    quota === null
                      ? null
                      : parseQuotaFromDollars(Number(quota)),
                }
              : {}),
          })
        ).data
      ),
    onSuccess: onSaved,
  })
  return (
    <form
      className='space-y-4'
      onSubmit={(e) => {
        e.preventDefault()
        if (valid && !save.isPending) save.mutate()
      }}
    >
      <p>
        {policy.recipient_name} · {policy.name} · #{policy.key_id}
      </p>
      <div>
        <Label htmlFor='managed-key-models'>{t('Available Models')}</Label>
        <MultiSelect
          id='managed-key-models'
          options={available.map((value) => ({ value, label: value }))}
          selected={models}
          onChange={setModels}
          disabled={save.isPending}
        />
      </div>
      <CompanyKeyQuota
        value={quota}
        onChange={setQuota}
        disabled={save.isPending}
      />
      {save.isError && <p role='alert'>{getServerErrorMessage(save.error)}</p>}
      <div className='flex gap-2'>
        <Button
          type='button'
          variant='outline'
          disabled={save.isPending}
          onClick={onBack}
        >
          {t('Back')}
        </Button>
        <Button type='submit' disabled={!valid || save.isPending}>
          {t('Save changes')}
        </Button>
      </div>
    </form>
  )
}
