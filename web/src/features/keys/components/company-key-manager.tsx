import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerFormClassName,
  sideDrawerFooterClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { SheetFooter } from '@/components/ui/sheet'
import { api } from '@/lib/api'
import { parseQuotaFromDollars, quotaUnitsToDollars } from '@/lib/format'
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

export function CompanyKeyManager({
  actorId,
  keyId,
  onClose,
}: {
  actorId: number
  keyId: number
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const current = useQuery({
    queryKey: ['company-key-policy', actorId, keyId],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<Result<Detail>>(`${base}/managed/${keyId}`, {
            signal,
          })
        ).data
      ).data,

    staleTime: 0,
    refetchOnWindowFocus: false,
  })

  if (current.isError) {
    return (
      <>
        <p role='alert'>{getServerErrorMessage(current.error)}</p>
        <Button onClick={onClose}>{t('Back')}</Button>
      </>
    )
  }
  if (!current.data || current.isFetching) {
    return <p role='status'>{t('Loading...')}</p>
  }
  return (
    <PolicyEditor
      key={keyId}
      detail={current.data}
      onBack={onClose}
      onSaved={() => {
        void client.invalidateQueries({ queryKey: ['keys'] })
        client.removeQueries({
          queryKey: ['company-key-policy', actorId, keyId],
          exact: true,
        })
        onClose()
      }}
    />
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
    <>
      <form
        id='company-policy-form'
        className={sideDrawerFormClassName('gap-5')}
        onSubmit={(e) => {
          e.preventDefault()
          if (valid && !save.isPending) save.mutate()
        }}
      >
        <SideDrawerSection>
          <SideDrawerSectionHeader
            title={t('Basic Information')}
            description={t('Set API key basic information')}
            icon={<KeyRound className='size-4' />}
            iconTone='info'
          />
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

          {save.isError && (
            <p role='alert'>{getServerErrorMessage(save.error)}</p>
          )}
        </SideDrawerSection>
        <CompanyKeyQuota
          value={quota}
          onChange={setQuota}
          disabled={save.isPending}
        />
      </form>
      <SheetFooter className={sideDrawerFooterClassName()}>
        <Button
          type='button'
          variant='outline'
          disabled={save.isPending}
          onClick={onBack}
        >
          {t('Close')}
        </Button>
        <Button
          type='submit'
          form='company-policy-form'
          disabled={!valid || save.isPending}
        >
          {t('Save changes')}
        </Button>
      </SheetFooter>
    </>
  )
}
