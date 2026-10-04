import { api } from '@/lib/api'
import type {
  ApiResponse,
  OIDCClient,
  OIDCClientRequestPayload,
  OIDCSigningKey,
} from './types'

function encodePath(value: string): string {
  return encodeURIComponent(value)
}

export async function listOIDCClients(): Promise<ApiResponse<OIDCClient[]>> {
  const res = await api.get('/api/oidc/clients/')
  return res.data
}

export async function createOIDCClient(
  payload: OIDCClientRequestPayload
): Promise<
  ApiResponse<{
    client: OIDCClient
    client_secret: string
  }>
> {
  const res = await api.post('/api/oidc/clients/', payload)
  return res.data
}

export async function updateOIDCClient(
  clientId: string,
  payload: OIDCClientRequestPayload
): Promise<ApiResponse<OIDCClient>> {
  const res = await api.put(`/api/oidc/clients/${encodePath(clientId)}`, payload)
  return res.data
}

export async function rotateOIDCClientSecret(
  clientId: string
): Promise<
  ApiResponse<{
    client: OIDCClient
    client_secret: string
  }>
> {
  const res = await api.post(
    `/api/oidc/clients/${encodePath(clientId)}/rotate_secret`,
    {}
  )
  return res.data
}

export async function enableOIDCClient(clientId: string): Promise<ApiResponse> {
  const res = await api.post(`/api/oidc/clients/${encodePath(clientId)}/enable`, {})
  return res.data
}

export async function disableOIDCClient(clientId: string): Promise<ApiResponse> {
  const res = await api.post(`/api/oidc/clients/${encodePath(clientId)}/disable`, {})
  return res.data
}

export async function deleteOIDCClient(clientId: string): Promise<ApiResponse> {
  const res = await api.delete(`/api/oidc/clients/${encodePath(clientId)}`)
  return res.data
}

export async function listOIDCSigningKeys(): Promise<ApiResponse<OIDCSigningKey[]>> {
  const res = await api.get('/api/oidc/signing-keys/')
  return res.data
}

export async function rotateOIDCSigningKey(): Promise<ApiResponse<OIDCSigningKey>> {
  const res = await api.post('/api/oidc/signing-keys/rotate', {})
  return res.data
}

export async function activateOIDCSigningKey(kid: string): Promise<ApiResponse<OIDCSigningKey>> {
  const res = await api.post(`/api/oidc/signing-keys/${encodePath(kid)}/activate`, {})
  return res.data
}
