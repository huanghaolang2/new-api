import { describe, expect, it } from 'vitest'
import type { AuthUser } from '@/stores/auth-store'
import { CompanyAccess, hasCompanyAccess, isCompanyUser } from '../company-access'

describe('company console capabilities', () => {
  const local: AuthUser = { id: 1, role: 1, username: 'local' }
  it('distinguishes an empty company grant from a local user', () => {
    expect(isCompanyUser(local)).toBe(false)
    const empty = { ...local, permissions: { company_access: [] } }
    expect(isCompanyUser(empty)).toBe(true)
    expect(hasCompanyAccess(empty, CompanyAccess.PersonalRead)).toBe(false)
  })

  it.each([
    [[CompanyAccess.PersonalRead], true, false],
    [[CompanyAccess.KeyIssue], false, true],
    [[CompanyAccess.PersonalRead, CompanyAccess.KeyIssue], true, true],
  ] as const)('checks each projected capability for %j', (access, personal, admin) => {
    const user = { ...local, permissions: { company_access: [...access] } }
    expect(hasCompanyAccess(user, CompanyAccess.PersonalRead)).toBe(personal)
    expect(hasCompanyAccess(user, CompanyAccess.KeyIssue)).toBe(admin)
  })
})
