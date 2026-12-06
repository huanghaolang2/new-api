import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerFormClassName,
  sideDrawerFooterClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SheetFooter } from '@/components/ui/sheet'
import { ModelPriceCell } from '@/features/pricing/components/model-price-cell'
import type { PricingModel } from '@/features/pricing/types'
import { api } from '@/lib/api'
import { parseQuotaFromDollars } from '@/lib/format'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { quotaInputValid } from '../lib/api-key-form'
import { CompanyKeyQuota } from './company-key-quota'
import {
  CompanyRecipientPicker,
  type Recipient,
} from './company-recipient-picker'

type Preview = {
  recipient_id: string
  recipient_name: string
  group_ratio: number
  models: Array<{ name: string; price?: PricingModel }>
}
type Receipt = {
  key_id: number
  recipient_name: string
  name: string
  models: string[]
}
type Envelope<T> = { success: boolean; data: T; message?: string }

// The employee picker passes a stable subject here. "self" is resolved from
// the verified company session on the server.
export function CompanyKeyIssue({
  actorId,
  initialRecipient,
  onClose,
}: {
  actorId: number
  initialRecipient: Recipient
  onClose: () => void
}) {
  const [recipient, setRecipient] = useState(initialRecipient)
  const [choosing, setChoosing] = useState(false)
  return (
    <>
      {choosing && (
        <CompanyRecipientPicker
          actorId={actorId}
          onCancel={() => setChoosing(false)}
          onSelect={(next) => {
            setRecipient(next)
            setChoosing(false)
          }}
        />
      )}
      <div
        hidden={choosing}
        className='flex min-h-0 flex-1 flex-col data-[hidden=true]:hidden'
        data-hidden={choosing}
      >
        <IssueForm
          key={recipient.id}
          onClose={onClose}
          actorId={actorId}
          recipient={recipient}
          onChangeRecipient={() => setChoosing(true)}
        />
      </div>
    </>
  )
}

function IssueForm({
  onChangeRecipient,
  onClose,
  recipient,
  actorId,
}: {
  recipient: Recipient
  onClose: () => void
  onChangeRecipient: () => void
  actorId: number
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [name, setName] = useState('')
  const [models, setModels] = useState<string[]>([])
  const [quota, setQuota] = useState<string | null>(null)
  const operation = useRef<{ payload: string; id: string } | null>(null)
  const query = useQuery({
    queryKey: [
      'company-key-models',
      actorId,
      recipient.id,
      recipient.selection,
    ],
    queryFn: async ({ signal }) => {
      const path = '/api/company/key-issues/models'
      const response = recipient.selection
        ? await api.post<Envelope<Preview>>(
            path,
            { recipient_id: recipient.id, selection: recipient.selection },
            { signal }
          )
        : await api.get<Envelope<Preview>>(path, {
            params: { recipient_id: recipient.id },
            signal,
          })
      return requireServerSuccess(response.data).data
    },
    retry: false,
  })
  const issuance = useMutation({
    mutationFn: async () => {
      const body = {
        recipient_id: recipient.id,
        ...(recipient.selection ? { selection: recipient.selection } : {}),
        ...(quota === null
          ? {}
          : { remain_quota: parseQuotaFromDollars(Number(quota)) }),
        name: name.trim(),
        models: [...models].sort(),
      }
      const payload = JSON.stringify(body)
      if (operation.current?.payload !== payload) {
        operation.current = { payload, id: crypto.randomUUID() }
      }
      const res = await api.post<Envelope<Receipt>>(
        '/api/company/key-issues',
        body,
        { headers: { 'Idempotency-Key': operation.current.id } }
      )
      return requireServerSuccess(res.data).data
    },
    onError: () => {
      void query.refetch()
    },
    onSuccess: (receipt) => {
      toast.success(
        t('API key issued to {{name}}', { name: receipt.recipient_name })
      )
      onClose()
      void client.invalidateQueries({ queryKey: ['keys'] })
    },
  })
  const preview = query.data
  const available = preview?.models ?? []
  const valid =
    quotaInputValid(quota) &&
    models.length > 0 &&
    models.every((m) => available.some((item) => item.name === m))
  return (
    <>
      <form
        id='company-key-issue-form'
        className={sideDrawerFormClassName('gap-5')}
        onSubmit={(e) => {
          e.preventDefault()
          if (valid && name.trim() && !issuance.isPending) issuance.mutate()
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
            {t('Recipient')}: {preview?.recipient_name ?? recipient.name}
            {recipient.selection && (
              <span className='text-muted-foreground ms-2'>
                ID {recipient.id}
              </span>
            )}
            <Button
              type='button'
              variant='link'
              size='sm'
              disabled={issuance.isPending}
              onClick={onChangeRecipient}
            >
              {t('Change')}
            </Button>
          </p>
          <div className='space-y-1'>
            <Label htmlFor='issued-key-name'>{t('Name')}</Label>
            <Input
              id='issued-key-name'
              value={name}
              maxLength={50}
              onChange={(e) => setName(e.target.value)}
              disabled={issuance.isPending}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='issued-models'>{t('Available Models')}</Label>
            <MultiSelect
              id='issued-models'
              options={available.map((m) => ({ label: m.name, value: m.name }))}
              selected={models}
              onChange={setModels}
              disabled={issuance.isPending || !available.length}
              placeholder={t('Select models')}
            />
          </div>

          {preview && !available.length && (
            <p role='status'>{t('No models available')}</p>
          )}
          {query.isLoading && <p role='status'>{t('Loading...')}</p>}
          {available
            .filter((item) => models.includes(item.name))
            .map((item) => (
              <div key={item.name}>
                <strong>{item.name}</strong>
                {item.price && preview ? (
                  <ModelPriceCell
                    model={{
                      ...item.price,
                      group_ratio: { current: preview.group_ratio },
                    }}
                    options={{ selectedGroup: 'current' }}
                  />
                ) : (
                  <p>{t('Not configured')}</p>
                )}
                {item.price &&
                  (item.price.billing_expr ||
                    item.price.billing_plugin_variants?.some(
                      (v) => v.billing_expr
                    )) && (
                    <details>
                      <summary className='cursor-pointer text-sm'>
                        {t('Billing expression')}
                      </summary>
                      {item.price.billing_expr && (
                        <code className='block break-all'>
                          {item.price.billing_expr}
                        </code>
                      )}
                      {item.price.billing_plugin_variants
                        ?.filter((v) => v.billing_expr)
                        .map((v) => (
                          <p key={v.plugin_key}>
                            {v.plugin_name}
                            <code className='block break-all'>
                              {v.billing_expr}
                            </code>
                          </p>
                        ))}
                    </details>
                  )}
              </div>
            ))}
          {query.error && (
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
          {issuance.error && (
            <p role='alert'>{getServerErrorMessage(issuance.error)}</p>
          )}
        </SideDrawerSection>
        <CompanyKeyQuota
          value={quota}
          onChange={setQuota}
          disabled={issuance.isPending}
        />
      </form>
      <SheetFooter className={sideDrawerFooterClassName()}>
        <Button type='button' variant='outline' onClick={onClose}>
          {t('Close')}
        </Button>
        <Button
          form='company-key-issue-form'
          type='submit'
          disabled={
            !valid || !name.trim() || issuance.isPending || query.isError
          }
        >
          {t('Save changes')}
        </Button>
      </SheetFooter>
    </>
  )
}
