import { WalletCards } from 'lucide-react'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerSwitchItemClassName,
} from '@/components/drawer-layout'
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
    <SideDrawerSection>
      <SideDrawerSectionHeader
        title={t('Quota Settings')}
        description={t('Set quota amount and limits')}
        icon={<WalletCards className='size-4' />}
        iconTone='success'
      />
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
      <div className={sideDrawerSwitchItemClassName()}>
        <div className='flex flex-col gap-0.5'>
          <Label htmlFor={id}>{t('Unlimited Quota')}</Label>
          <span className='text-muted-foreground text-xs'>
            {t('Enable unlimited quota for this API key')}
          </span>
        </div>
        <Switch
          id={id}
          checked={props.value === null}
          disabled={props.disabled}
          onCheckedChange={(checked) => props.onChange(checked ? null : '')}
        />
      </div>
    </SideDrawerSection>
  )
}
