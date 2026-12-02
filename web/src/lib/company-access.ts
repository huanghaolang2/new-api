import type { AuthUser } from '@/stores/auth-store'

export enum CompanyAccess {
  PersonalRead = 'personal_read',
  KeyIssue = 'key_issue',
}

export function isCompanyUser(user: AuthUser | null | undefined): boolean {
  return user?.permissions?.company_access !== undefined
}

export function hasCompanyAccess(
  user: AuthUser | null | undefined,
  capability: CompanyAccess
): boolean {
  return user?.permissions?.company_access?.includes(capability) === true
}
