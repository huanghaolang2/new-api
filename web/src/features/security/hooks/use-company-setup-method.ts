import { useQuery } from '@tanstack/react-query'

import { checkVerificationMethods } from '@/features/auth/secure-verification'
import { isCompanyUser } from '@/lib/company-access'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

export function useCompanySetupMethod(
  scope: 'passkey.register' | '2fa.setup',
  needed: boolean
) {
  const { user, session } = useAuthStore((s) => s.auth)
  const enabled = needed && isCompanyUser(user)
  const query = useQuery({
    queryKey: ['company-setup-method', user?.id, session?.sid, scope],
    queryFn: ({ signal }) => checkVerificationMethods(scope, signal),
    enabled,
    retry: false,
  })
  if (!enabled) return { disabled: false }
  if (query.isError) {
    return { disabled: true, reason: getServerErrorMessage(query.error) }
  }
  if (!query.data) return { disabled: true }
  if (query.data.methods.some((method) => method.available)) {
    return { disabled: false }
  }
  return {
    disabled: true,
    reason:
      query.data.methods[0]?.reason || 'No linked OAuth provider is available.',
  }
}
