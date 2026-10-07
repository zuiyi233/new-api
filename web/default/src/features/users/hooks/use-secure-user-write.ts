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
import { useCallback } from 'react'
import { toast } from 'sonner'
import { useSecureVerification } from '@/features/auth/secure-verification'
import {
  extractVerificationInfo,
  isVerificationRequiredError,
} from '@/lib/secure-verification'
import type { StartVerificationOptions } from '@/features/auth/secure-verification'

export interface SecureUserWriteOptions extends StartVerificationOptions {
  // 目标敏感写操作绑定的 proof scope 与上下文（与后端 requireAdminUserProof
  // 的 VerificationOperation 一致，签发与消费必须逐字一致）。
  scope: string
  context: Record<string, unknown>
}

/**
 * LOCAL-ADAPT: 用户管理敏感写操作（启用/禁用/改角色/删除/建号/改密/
 * 重置 passkey·2FA）在 rc.41 强制 step-up proof。该 hook 复用
 * auth/secure-verification 的验证对话框：
 *  1. 先以无 proof 的方式发起写操作；
 *  2. 后端 403（SECURITY_PROOF_*）时弹出验证框并按 scope/context 签发 proof；
 *  3. 验证成功后以 X-Security-Proof 头重放该写操作。
 */
export function useSecureUserWrite() {
  const verification = useSecureVerification()

  const runWithProof = useCallback(
    async (
      action: (proofToken: string) => Promise<unknown>,
      options: SecureUserWriteOptions
    ): Promise<unknown> => {
      try {
        return await action('')
      } catch (error) {
        if (!isVerificationRequiredError(error)) throw error
        const info = extractVerificationInfo(error)
        toast.info(info.message)
        await verification.startVerification(action, options)
        return null
      }
    },
    [verification]
  )

  return { ...verification, runWithProof }
}
