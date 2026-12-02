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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ProviderFormDialog } from '../components/provider-form-dialog'
import { ProviderTable } from '../components/provider-table'
import { companyProviderPreset } from '../types'

afterEach(() => vi.restoreAllMocks())

function showForm(existing = false) {
  const provider = { ...companyProviderPreset, id: 15 }
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ProviderFormDialog
        open
        provider={existing ? provider : null}
        onOpenChange={vi.fn()}
        serverAddress='http://localhost:10666'
      />
    </QueryClientProvider>
  )
}

it('saves the fixed company preset without a secret or static endpoints', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  showForm()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Select preset' })
  )
  await userEvent.click(
    await screen.findByRole('option', { name: 'Company sign-in' })
  )
  expect(
    screen.queryByPlaceholderText('OAuth Client Secret')
  ).not.toBeInTheDocument()
  expect(screen.getByText('http://localhost:10666/oauth/company')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Create Provider' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/custom-oauth-provider/',
      expect.objectContaining({
        slug: 'company',
        client_id: 'ai-gateway',
        auth_style: 3,
        client_secret: '',
        authorization_endpoint: '',
        token_endpoint: '',
        user_info_endpoint: '',
        scopes: 'openid profile',
        user_id_field: 'sub',
      })
    )
  )
})

it('keeps the client secret required for a new ordinary provider', async () => {
  const post = vi.spyOn(api, 'post')
  showForm()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Create Provider' })
  )
  expect(await screen.findByText('Required')).toBeVisible()
  expect(screen.getByPlaceholderText('OAuth Client Secret')).toHaveAttribute(
    'aria-invalid',
    'true'
  )
  expect(post).not.toHaveBeenCalled()
})

it('only submits enabled for an existing company provider', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  showForm(true)
  expect(await screen.findByText('ai-gateway')).toBeVisible()
  expect(
    screen.queryByPlaceholderText('OAuth Client Secret')
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('switch', { name: 'Enabled' }))
  await userEvent.click(screen.getByRole('button', { name: 'Update Provider' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/custom-oauth-provider/15', {
      enabled: false,
    })
  )
})

it('omits the delete menu on a managed company provider row', () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ProviderTable
        providers={[{ ...companyProviderPreset, id: 15 }]}
        onEdit={vi.fn()}
        onCreate={vi.fn()}
      />
    </QueryClientProvider>
  )
  expect(screen.getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Open menu' })
  ).not.toBeInTheDocument()
})
