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
import { api, type ApiRequestConfig } from '@/lib/api'
import type { PermissionCatalog } from '@/lib/admin-permissions'
import type { CustomOAuthBinding } from '@/lib/oauth'
import type {
  GetEntitlementsResponse,
  AddEntitlementPayload,
  UpdateEntitlementPayload,
} from './lib/entitlement-types'
import type {
  User,
  GetUsersParams,
  GetUsersResponse,
  SearchUsersParams,
  UserFormData,
  ManageUserAction,
  ManageUserQuotaPayload,
  ManageUserConcurrencyPayload,
  ManageUserMakeupCardPayload,
  ApiResponse,
} from './types'

// ============================================================================
// User Management APIs
// ============================================================================

/**
 * Get paginated users list
 */
export async function getUsers(
  params: GetUsersParams = {}
): Promise<GetUsersResponse> {
  const { p = 1, page_size = 10, sort_by, sort_order } = params
  const res = await api.get('/api/user/', {
    params: {
      p,
      page_size,
      sort_by,
      sort_order,
    },
  })
  return res.data
}

/**
 * Build the search query string for the user list endpoint. Pure function so
 * the sort parameter contract is unit-testable without an HTTP layer.
 */
export function buildSearchUsersQuery(params: SearchUsersParams): string {
  const {
    keyword = '',
    group = '',
    role = '',
    status = '',
    p = 1,
    page_size = 10,
    sort_by,
    sort_order,
  } = params
  const queryParams = new URLSearchParams()
  queryParams.set('keyword', keyword)
  queryParams.set('group', group)
  if (role) queryParams.set('role', role)
  if (status) queryParams.set('status', status)
  queryParams.set('p', String(p))
  queryParams.set('page_size', String(page_size))
  if (sort_by) queryParams.set('sort_by', sort_by)
  if (sort_order) queryParams.set('sort_order', sort_order)
  return queryParams.toString()
}

/**
 * Search users by keyword or group
 */
export async function searchUsers(
  params: SearchUsersParams
): Promise<GetUsersResponse> {
  const res = await api.get(`/api/user/search?${buildSearchUsersQuery(params)}`)
  return res.data
}

/**
 * Get single user by ID
 */
export async function getUser(id: number): Promise<ApiResponse<User>> {
  const res = await api.get(`/api/user/${id}`)
  return res.data
}

/**
 * Axios config for an admin user write. rc.41 step-up proof: when securityProof
 * is present it is forwarded as X-Security-Proof (single-use, scope-bound);
 * skipErrorHandler lets the caller's verification flow surface the 403.
 */
function adminWriteConfig(securityProof?: string): ApiRequestConfig {
  return {
    headers: securityProof ? { 'X-Security-Proof': securityProof } : undefined,
    skipErrorHandler: true,
  }
}

/**
 * Create a new user
 * securityProof is required by the backend only when creating an admin/member-grade
 * account (scope admin.user.create); pass the proof obtained from POST /api/verify.
 */
export async function createUser(
  data: UserFormData,
  securityProof?: string
): Promise<ApiResponse<User>> {
  const res = await api.post('/api/user/', data, adminWriteConfig(securityProof))
  return res.data
}

/**
 * Update an existing user
 */
export async function updateUser(
  data: UserFormData & { id: number },
  securityProof?: string
): Promise<ApiResponse<Partial<User>>> {
  const res = await api.put(
    '/api/user/',
    data,
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Delete a single user (hard delete).
 * Requires proof scope admin.user.delete when the target allows it.
 */
export async function deleteUser(
  id: number,
  securityProof?: string
): Promise<ApiResponse> {
  const res = await api.delete(
    `/api/user/${id}/`,
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Manage user (promote, demote, enable, disable, delete).
 * Requires proof scope admin.user.manage (or admin.user.delete when action is delete).
 */
export async function manageUser(
  id: number,
  action: ManageUserAction,
  securityProof?: string
): Promise<ApiResponse<Partial<User>>> {
  const res = await api.post(
    '/api/user/manage',
    { id, action },
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Adjust user quota atomically (add/subtract/override)
 */
export async function adjustUserQuota(
  payload: ManageUserQuotaPayload
): Promise<ApiResponse<Partial<User>>> {
  const res = await api.post('/api/user/manage', payload)
  return res.data
}

/**
 * Set or clear user concurrency override
 */
export async function adjustUserConcurrency(
  payload: ManageUserConcurrencyPayload
): Promise<ApiResponse<Partial<User>>> {
  const res = await api.post('/api/user/manage', payload)
  return res.data
}

/**
 * Grant makeup cards to a user manually
 */
export async function grantUserMakeupCards(
  payload: ManageUserMakeupCardPayload
): Promise<ApiResponse<Partial<User>>> {
  const res = await api.post('/api/user/manage', payload)
  return res.data
}

/**
 * Reset user's Passkey registration (requires proof scope admin.user.passkey.reset)
 */
export async function resetUserPasskey(
  id: number,
  securityProof?: string
): Promise<ApiResponse> {
  const res = await api.delete(
    `/api/user/${id}/reset_passkey`,
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Reset user's Two-Factor Authentication setup
 * (requires proof scope admin.user.2fa.disable)
 */
export async function resetUserTwoFA(
  id: number,
  securityProof?: string
): Promise<ApiResponse> {
  const res = await api.delete(
    `/api/user/${id}/2fa`,
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Get all available groups
 */
export async function getGroups(): Promise<ApiResponse<string[]>> {
  const res = await api.get('/api/group/')
  return res.data
}

/**
 * Get the permission catalog (resources, actions, and role baselines).
 * Source of truth lives in the backend authz package.
 */
export async function getPermissionCatalog(): Promise<PermissionCatalog> {
  const res = await api.get('/api/authz/catalog')
  return {
    resources: res.data?.data?.resources ?? [],
    roles: res.data?.data?.roles ?? [],
  }
}

// ============================================================================
// Admin Binding Management APIs
// ============================================================================

/**
 * Get user's custom OAuth bindings (admin)
 */
export async function getUserOAuthBindings(
  userId: number
): Promise<ApiResponse<CustomOAuthBinding[]>> {
  const res = await api.get(`/api/user/${userId}/oauth/bindings`)
  return res.data
}

/**
 * Clear a user's built-in binding (admin)
 * (requires proof scope admin.user.binding.clear)
 */
export async function adminClearUserBinding(
  userId: number,
  bindingType: string,
  securityProof?: string
): Promise<ApiResponse> {
  const res = await api.delete(
    `/api/user/${userId}/bindings/${bindingType}`,
    adminWriteConfig(securityProof)
  )
  return res.data
}

/**
 * Unbind custom OAuth for a user (admin)
 */
export async function adminUnbindCustomOAuth(
  userId: number,
  providerId: number
): Promise<ApiResponse> {
  const res = await api.delete(
    `/api/user/${userId}/oauth/bindings/${providerId}`
  )
  return res.data
}

// ============================================================================
// User Entitlement APIs
// ============================================================================

export async function getUserEntitlements(
  userId: number
): Promise<GetEntitlementsResponse> {
  const res = await api.get(`/api/user/${userId}/entitlements`)
  return res.data
}

export async function addUserEntitlement(
  userId: number,
  payload: AddEntitlementPayload
): Promise<ApiResponse> {
  const res = await api.post(`/api/user/${userId}/entitlements`, payload)
  return res.data
}

export async function updateUserEntitlement(
  userId: number,
  payload: UpdateEntitlementPayload
): Promise<ApiResponse> {
  const res = await api.put(`/api/user/${userId}/entitlements`, payload)
  return res.data
}
