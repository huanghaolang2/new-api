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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import * as sessionApi from '@/lib/api'
import { CompanyAccess } from '@/lib/company-access'
import { Route as CallbackRoute } from '@/routes/oauth/$provider'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

const bundle: AuthBundle = {
  access_token: 'local-test-access',
  token_type: 'Bearer',
  access_expires_at: 9999999999,
  user: {
    id: 42,
    username: 'test-owner',
    role: 1,
    permissions: { company_access: [CompanyAccess.PersonalRead] },
  },
  session: {
    sid: 'company-test-sid',
    current: true,
    login_method: 'oauth:company',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 9999999999,
  },
}
function showCallback() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    custom_oauth_providers: [{ slug: 'company', login_mode: 'company_oidc' }],
  })
  const root = createRootRoute({ component: Outlet })
  const routes = [
    createRoute({
      getParentRoute: () => root,
      path: '/oauth/$provider',
      component: CallbackRoute.options.component,
    }),
    createRoute({
      getParentRoute: () => root,
      path: '/dashboard/overview',
      component: () => <div>Employee overview</div>,
    }),
    createRoute({
      getParentRoute: () => root,
      path: '/sign-in',
      component: () => <div>Sign in</div>,
    }),
  ]
  const router = createRouter({
    routeTree: root.addChildren(routes),
    history: createMemoryHistory({
      initialEntries: ['/oauth/company?code=once&state=attempt&redirect=/keys'],
    }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset('idle')
})

it('enters the fixed overview after the company callback issues a local session', async () => {
  vi.spyOn(sessionApi.api, 'get').mockResolvedValue({
    data: { success: true, data: bundle },
  })
  const router = showCallback()
  expect(await screen.findByText('Employee overview')).toBeVisible()
  expect(router.state.location.pathname).toBe('/dashboard/overview')
  expect(useAuthStore.getState().auth.user?.id).toBe(42)
})

it('refreshes a cold browser session and proves the original state without resending the authorization code', async () => {
  const get = vi
    .spyOn(sessionApi.api, 'get')
    .mockImplementation(async (url, config) => {
      if (url !== '/api/oauth/company') throw new Error('Unexpected endpoint')
      return {
        data: {
          success: true,
          data: {
            company_recovery:
              config?.params &&
              typeof config.params === 'object' &&
              'code' in config.params
                ? 'check_session'
                : 'already_completed',
          },
        },
      }
    })
  const refresh = vi
    .spyOn(sessionApi, 'refreshAuthentication')
    .mockImplementation(async () => {
      useAuthStore.getState().auth.setBundle(bundle)
      return { kind: 'authenticated', bundle }
    })
  showCallback()
  expect(await screen.findByText('Employee overview')).toBeVisible()
  expect(refresh).toHaveBeenCalledTimes(1)
  expect(get.mock.calls.map(([, config]) => config?.params)).toEqual([
    {
      state: 'attempt',
      code: 'once',
      error: undefined,
      error_description: undefined,
    },
    { state: 'attempt' },
  ])
})

it('keeps a stopped callback on a safe page; only Retry starts a fresh authorization', async () => {
  vi.spyOn(sessionApi.api, 'get').mockResolvedValue({
    data: { success: false, code: 'COMPANY_ACCESS_DENIED' },
  })
  const post = vi.spyOn(sessionApi.api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        flow_token: 'new-state',
        authorization_url: 'https://identity.example.test/authorize?state=new',
      },
    },
  })
  const open = vi.spyOn(window, 'open').mockReturnValue(null)
  showCallback()
  expect(
    await screen.findByText('Unauthorized, insufficient privileges')
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  expect(open).toHaveBeenCalledWith(
    'https://identity.example.test/authorize?state=new',
    '_self'
  )
})
