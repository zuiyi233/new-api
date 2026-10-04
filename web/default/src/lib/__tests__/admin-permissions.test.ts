import { describe, expect, it } from 'vitest'
import {
  ADMIN_ROLE_KEY,
  EMPTY_PERMISSION_CATALOG,
  hasPermission,
  normalizeAdminPermissions,
  roleGrants,
  type PermissionCatalog,
} from '../admin-permissions'
import { ROLE } from '../roles'
import type { AuthUser } from '@/stores/auth-store'

const catalog: PermissionCatalog = {
  resources: [
    {
      resource: 'channel',
      label_key: 'Channel Management',
      actions: [
        { action: 'read', label_key: 'Read channels', description_key: 'd1' },
        {
          action: 'sensitive_write',
          label_key: 'Edit sensitive channel settings',
          description_key: 'd2',
        },
      ],
    },
  ],
  roles: [
    {
      key: 'root',
      name: 'Root',
      built_in: true,
      superuser: true,
      grants: {
        channel: { read: true, sensitive_write: true },
      },
    },
    {
      key: ADMIN_ROLE_KEY,
      name: 'Admin',
      built_in: true,
      superuser: false,
      grants: {
        channel: { read: true, sensitive_write: false },
      },
    },
  ],
}

function makeUser(role: number, adminPermissions?: Record<string, Record<string, boolean>>): AuthUser {
  return {
    id: 1,
    username: 'tester',
    role,
    permissions: adminPermissions
      ? { admin_permissions: adminPermissions }
      : undefined,
  }
}

describe('admin-permissions', () => {
  it('hasPermission grants root everything implicitly', () => {
    const root = makeUser(ROLE.SUPER_ADMIN)
    expect(hasPermission(root, 'channel', 'sensitive_write')).toBe(true)
    expect(hasPermission(root, 'channel', 'read')).toBe(true)
  })

  it('hasPermission reads the capability matrix for admins', () => {
    const admin = makeUser(ROLE.ADMIN, {
      channel: { read: true, sensitive_write: false },
    })
    expect(hasPermission(admin, 'channel', 'read')).toBe(true)
    expect(hasPermission(admin, 'channel', 'sensitive_write')).toBe(false)
    expect(hasPermission(admin, 'unknown', 'read')).toBe(false)
  })

  it('hasPermission denies missing users and missing matrices', () => {
    expect(hasPermission(null, 'channel', 'read')).toBe(false)
    const plainAdmin = makeUser(ROLE.ADMIN)
    expect(hasPermission(plainAdmin, 'channel', 'read')).toBe(false)
    const user = makeUser(ROLE.USER)
    expect(hasPermission(user, 'channel', 'read')).toBe(false)
  })

  it('roleGrants returns the baseline matrix of a role key', () => {
    const grants = roleGrants(catalog, ADMIN_ROLE_KEY)
    expect(grants.channel.read).toBe(true)
    expect(grants.channel.sensitive_write).toBe(false)
    expect(roleGrants(catalog, 'missing')).toEqual({})
  })

  it('normalizeAdminPermissions fills gaps with the admin baseline', () => {
    const normalized = normalizeAdminPermissions(
      { channel: { sensitive_write: true } },
      catalog
    )
    expect(normalized.channel.read).toBe(true)
    expect(normalized.channel.sensitive_write).toBe(true)
    expect(Object.keys(normalized)).toEqual(['channel'])
  })

  it('normalizeAdminPermissions handles null and empty catalog', () => {
    const fromNull = normalizeAdminPermissions(null, catalog)
    expect(fromNull.channel.read).toBe(true)
    expect(fromNull.channel.sensitive_write).toBe(false)

    expect(normalizeAdminPermissions({}, EMPTY_PERMISSION_CATALOG)).toEqual({})
  })
})
