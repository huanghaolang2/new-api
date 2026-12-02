import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'

export function CompanyKeyQuota(props: {
  value: string | null
  onChange: (value: string | null) => void
  disabled: boolean
}) {
  const { t } = useTranslation()
  const id = useId()
  return (
    <div className='space-y-2'>
      <div className='flex items-center gap-2'>
        <Switch
          id={id}
          checked={props.value === null}
          disabled={props.disabled}
          onCheckedChange={(checked) => props.onChange(checked ? null : '')}
        />
        <Label htmlFor={id}>{t('Unlimited Quota')}</Label>
      </div>
      {props.value !== null && (
        <>
          <Label htmlFor={`${id}-amount`}>
            {t('Remaining Quota ({{currency}})', {
              currency: getCurrencyLabel(),
            })}
          </Label>
          <Input
            id={`${id}-amount`}
            type='number'
            min='0'
            step={getCurrencyDisplay().meta.kind === 'tokens' ? '1' : 'any'}
            value={props.value}
            required
            disabled={props.disabled}
            onChange={(e) => props.onChange(e.target.value)}
          />
        </>
      )}
    </div>
  )
}
