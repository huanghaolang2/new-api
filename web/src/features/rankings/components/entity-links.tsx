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
import { Link } from '@tanstack/react-router'
import { createContext, useContext } from 'react'

import { useStatus } from '@/hooks/use-status'
import {
  getModuleAccessFromStatus,
  moduleAccessForUser,
} from '@/lib/nav-modules'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

const PricingLinksContext = createContext(false)

export function PricingLinksProvider({
  children,
}: {
  children: React.ReactNode
}) {
  const user = useAuthStore((s) => s.auth.user)
  const { status, accessReady } = useStatus()
  const pricingLinks = moduleAccessForUser(
    getModuleAccessFromStatus(status, 'pricing'),
    user,
    accessReady
  ).enabled
  return (
    <PricingLinksContext value={pricingLinks}>{children}</PricingLinksContext>
  )
}

type EntityLinkBaseProps = {
  className?: string
  children?: React.ReactNode
}

type ModelLinkProps = EntityLinkBaseProps & {
  /** model_name as it appears in the pricing API. Used as the route param. */
  modelName: string
}

/**
 * Link wrapping a model name. Navigates to the existing model details
 * page (`/pricing/{modelName}`). Renders the model name itself by
 * default; pass `children` to wrap arbitrary content.
 *
 * A subtle persistent underline acts as the link affordance (so
 * clickability is obvious in lists with dozens of entries) and brightens
 * on hover.
 */
export function ModelLink(props: ModelLinkProps) {
  const allowed = useContext(PricingLinksContext)
  if (!allowed) {
    return (
      <span className={props.className}>
        {props.children ?? props.modelName}
      </span>
    )
  }
  return (
    <Link
      to='/pricing/$modelId'
      params={{ modelId: props.modelName }}
      className={cn(
        'decoration-foreground/30 hover:decoration-foreground underline decoration-1 underline-offset-4 transition-colors',
        props.className
      )}
    >
      {props.children ?? props.modelName}
    </Link>
  )
}

type VendorLinkProps = EntityLinkBaseProps & {
  /** Display name of the vendor (e.g. "Google", "OpenAI"). */
  vendor: string
}

/**
 * Link wrapping a vendor name. Navigates to the pricing page filtered by
 * that vendor (`/pricing?vendor={vendor}`). Renders the vendor name
 * itself by default. Uses the same subtle persistent underline as
 * {@link ModelLink}, scaled for the smaller secondary text it usually
 * wraps.
 */
export function VendorLink(props: VendorLinkProps) {
  const allowed = useContext(PricingLinksContext)
  if (!allowed) {
    return (
      <span className={props.className}>{props.children ?? props.vendor}</span>
    )
  }
  return (
    <Link
      to='/pricing'
      search={{ vendor: props.vendor }}
      className={cn(
        'hover:text-foreground underline decoration-current/40 decoration-1 underline-offset-2 transition-colors hover:decoration-current',
        props.className
      )}
    >
      {props.children ?? props.vendor}
    </Link>
  )
}
