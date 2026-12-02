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
import { useNavigate, useSearch } from '@tanstack/react-router'
import axios from 'axios'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { api, refreshAuthentication } from '@/lib/api'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import { openCompanyAuthorization, startCompanyLogin } from '../api'
import { AuthLayout } from '../auth-layout'
import { useAuthRedirect } from '../hooks/use-auth-redirect'
import type { LoginResult } from '../secure-verification/types'
import {
  COMPANY_OAUTH_SLUG,
  COMPANY_OVERVIEW_PATH,
  OAuthLoginMode,
} from '../types'
import { OAuthCallbackScreen } from './oauth-callback-screen'

enum CompanyRecovery {
  Reauthorize = 'reauthorize',
  CheckSession = 'check_session',
  AlreadyCompleted = 'already_completed',
}

type RecoveryResult = {
  company_recovery: CompanyRecovery
  authorization_url?: string
}

type CompanyCallbackParams = {
  state: string
  code?: string
  error?: string
  error_description?: string
}

enum CallbackFailure {
  Denied,
  Expired,
  Unavailable,
  Failed,
}

function companyCallbackFailure(error: unknown): CallbackFailure {
  const status = axios.isAxiosError(error) ? error.response?.status : undefined
  const code = AuthOperationError.from(error).code
  if (status === 403 || code === 'COMPANY_ACCESS_DENIED') {
    return CallbackFailure.Denied
  }
  if (status === 401 || code === 'COMPANY_SESSION_INVALID') {
    return CallbackFailure.Expired
  }
  if (
    status === 503 ||
    code === 'COMPANY_AUTH_UNAVAILABLE' ||
    code === 'COMPANY_REFRESH_UNCERTAIN'
  ) {
    return CallbackFailure.Unavailable
  }
  return CallbackFailure.Failed
}

async function fetchCompanyCallback(params: CompanyCallbackParams) {
  const { data } = await api.get<{
    success: boolean
    code?: string
    data?: LoginResult | RecoveryResult
  }>('/api/oauth/company', {
    params,
    skipAuthRefresh: true,
    skipErrorHandler: true,
    skipBusinessError: true,
    disableDuplicate: true,
  })
  if (!data.success || !data.data) {
    throw new AuthOperationError('OAuth failed', data.code)
  }
  return data.data
}

async function finishCompanyCallback(params: CompanyCallbackParams) {
  if (!params.state) throw new AuthOperationError('OAuth failed')
  const startingSID = useAuthStore.getState().auth.session?.sid
  const data = await fetchCompanyCallback(params)
  if (startingSID !== useAuthStore.getState().auth.session?.sid) {
    throw new AuthOperationError('OAuth failed')
  }
  if (
    !('company_recovery' in data) ||
    data.company_recovery !== CompanyRecovery.CheckSession
  ) {
    return { data, sid: startingSID }
  }

  // The refresh cookie is scoped to /api/user/auth. Only a callback whose
  // browser ownership was established can ask for this state-only recheck.
  const refreshed = await refreshAuthentication()
  if (refreshed.kind !== 'authenticated') {
    const fault =
      refreshed.kind === 'transient_error'
        ? 'COMPANY_AUTH_UNAVAILABLE'
        : 'COMPANY_SESSION_INVALID'
    throw new AuthOperationError('OAuth failed', fault)
  }
  const sid = refreshed.bundle.session.sid
  if (useAuthStore.getState().auth.session?.sid !== sid) {
    throw new AuthOperationError('OAuth failed')
  }
  const verified = await fetchCompanyCallback({ state: params.state })
  if (
    !('company_recovery' in verified) ||
    verified.company_recovery !== CompanyRecovery.AlreadyCompleted
  ) {
    throw new AuthOperationError('OAuth failed')
  }
  return { data: verified, sid }
}

export function CompanyCallbackRoute(props: { ordinaryProvider: ReactNode }) {
  const { status, loading, error } = useStatus()
  const provider = status?.custom_oauth_providers?.find(
    (entry) => entry.slug === COMPANY_OAUTH_SLUG
  )
  if (loading && !status) {
    return <OAuthCallbackScreen provider={COMPANY_OAUTH_SLUG} mode='login' />
  }
  if (provider && provider.login_mode !== OAuthLoginMode.Company) {
    return props.ordinaryProvider
  }
  if (error && !status) {
    return <CompanyCallbackError failure={CallbackFailure.Unavailable} />
  }
  return <CompanyLoginCallback />
}

function CompanyCallbackError(props: { failure: CallbackFailure }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [retrying, setRetrying] = useState(false)
  const [retryFailed, setRetryFailed] = useState(false)
  const failure = retryFailed ? CallbackFailure.Unavailable : props.failure
  const descriptions = {
    [CallbackFailure.Denied]: t('Unauthorized, insufficient privileges'),
    [CallbackFailure.Expired]: t('Login flow expired. Please sign in again.'),
    [CallbackFailure.Unavailable]: t('Please try again later.'),
    [CallbackFailure.Failed]: t('Verification failed. Please try again.'),
  }
  const retry = async () => {
    if (retrying) return
    setRetrying(true)
    try {
      await startCompanyLogin()
    } catch {
      setRetryFailed(true)
    } finally {
      setRetrying(false)
    }
  }
  return (
    <AuthLayout>
      <ErrorState
        title={t('OAuth failed')}
        description={descriptions[failure]}
        action={
          <>
            <Button disabled={retrying} onClick={() => void retry()}>
              {t('Retry')}
            </Button>
            <Button
              variant='outline'
              onClick={() => void navigate({ to: '/sign-in', replace: true })}
            >
              {t('Back to login')}
            </Button>
          </>
        }
      />
    </AuthLayout>
  )
}

function CompanyLoginCallback() {
  const navigate = useNavigate()
  const { handleLoginResult } = useAuthRedirect()
  const search = useSearch({
    from: '/oauth/$provider',
  }) as CompanyCallbackParams
  const [failure, setFailure] = useState<CallbackFailure>()
  const exchange = useRef<{
    key: string
    request: ReturnType<typeof finishCompanyCallback>
  } | null>(null)
  const completed = useRef<string | null>(null)
  useEffect(() => {
    const params = {
      state: search.state,
      code: search.code,
      error: search.error,
      error_description: search.error_description,
    }
    const key = JSON.stringify(params)
    if (completed.current === key) return
    if (exchange.current?.key !== key) {
      exchange.current = { key, request: finishCompanyCallback(params) }
      setFailure(undefined)
    }
    let active = true
    void exchange.current.request
      .then(async ({ data, sid }) => {
        if (!active) return
        if (useAuthStore.getState().auth.session?.sid !== sid) {
          throw new AuthOperationError('OAuth failed')
        }
        completed.current = key
        if ('company_recovery' in data) {
          if (data.company_recovery === CompanyRecovery.Reauthorize) {
            openCompanyAuthorization(data.authorization_url)
          } else if (
            data.company_recovery === CompanyRecovery.AlreadyCompleted &&
            sid
          ) {
            await navigate({ href: COMPANY_OVERVIEW_PATH, replace: true })
          } else {
            throw new AuthOperationError('OAuth failed')
          }
        } else {
          await handleLoginResult(data, COMPANY_OVERVIEW_PATH)
        }
      })
      .catch((error: unknown) => {
        if (active) setFailure(companyCallbackFailure(error))
      })
    return () => {
      active = false
    }
  }, [
    search.state,
    search.code,
    search.error,
    search.error_description,
    handleLoginResult,
    navigate,
  ])
  if (failure !== undefined) return <CompanyCallbackError failure={failure} />
  return <OAuthCallbackScreen provider={COMPANY_OAUTH_SLUG} mode='login' />
}
