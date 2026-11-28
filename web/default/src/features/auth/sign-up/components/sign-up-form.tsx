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
import { useEffect, useMemo, useState } from 'react'
import type { z } from 'zod'
import { useForm, useWatch } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { Link } from '@tanstack/react-router'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { useStatus } from '@/hooks/use-status'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/password-input'
import {
  PasswordConfirmationStatus,
  PasswordStrength,
} from '@/components/password-strength'
import { Turnstile } from '@/components/turnstile'
import { register, wechatLoginByCode } from '@/features/auth/api'
import { LegalConsent } from '@/features/auth/components/legal-consent'
import { OAuthProviders } from '@/features/auth/components/oauth-providers'
import { registerFormSchema } from '@/features/auth/constants'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { useEmailVerification } from '@/features/auth/hooks/use-email-verification'
import { useTurnstile } from '@/features/auth/hooks/use-turnstile'
import { getAffiliateCode } from '@/features/auth/lib/storage'
import type { AuthFormProps } from '@/features/auth/types'

export function SignUpForm(props: AuthFormProps) {
  const { t } = useTranslation()
  const { className, redirectTo, ...formProps } = props
  const [isLoading, setIsLoading] = useState(false)
  const [registrationSucceeded, setRegistrationSucceeded] = useState(false)
  const [verificationCode, setVerificationCode] = useState('')
  const [registrationCode, setRegistrationCode] = useState('')
  const [agreedToLegal, setAgreedToLegal] = useState(false)
  const [wechatCode, setWeChatCode] = useState('')
  const [isWeChatDialogOpen, setIsWeChatDialogOpen] = useState(false)
  const [isWeChatSubmitting, setIsWeChatSubmitting] = useState(false)
  const legalConsentErrorMessage = t('Please agree to the legal terms first')

  const { status, loading: statusLoading } = useStatus()
  const {
    isTurnstileEnabled,
    turnstileSiteKey,
    turnstileToken,
    setTurnstileToken,
    validateTurnstile,
  } = useTurnstile()
  const { redirectToLogin, handleLoginSuccess } = useAuthRedirect()
  const {
    isSending: isSendingCode,
    secondsLeft,
    isActive,
    sendCode,
  } = useEmailVerification({
    turnstileToken,
    validateTurnstile,
  })

  const form = useForm<z.infer<typeof registerFormSchema>>({
    resolver: zodResolver(registerFormSchema),
    defaultValues: {
      username: '',
      email: '',
      password: '',
      confirmPassword: '',
    },
  })

  const passwordValue = useWatch({ control: form.control, name: 'password' })
  const confirmationValue = useWatch({
    control: form.control,
    name: 'confirmPassword',
  })
  const emailValue = form.watch('email')
  const emailVerificationRequired = !!status?.email_verification
  const hasUserAgreement = Boolean(status?.user_agreement_enabled)
  const hasPrivacyPolicy = Boolean(status?.privacy_policy_enabled)
  const hasRefundPolicy = Boolean(status?.refund_policy_enabled)
  const hasUsagePolicy = Boolean(status?.usage_policy_enabled)
  const hasServiceSpecificTerms = Boolean(
    status?.service_specific_terms_enabled
  )
  const requiresLegalConsent =
    hasUserAgreement ||
    hasPrivacyPolicy ||
    hasRefundPolicy ||
    hasUsagePolicy ||
    hasServiceSpecificTerms
  const authActionDisabled =
    statusLoading || (requiresLegalConsent && !agreedToLegal)
  const oauthRegisterEnabled =
    status?.oauth_register_enabled ??
    status?.data?.oauth_register_enabled ??
    true
  const registerEnabled =
    status?.register_enabled ?? status?.data?.register_enabled ?? true
  const passwordRegisterEnabled =
    status?.password_register_enabled ??
    status?.data?.password_register_enabled ??
    true
  const canUsePasswordRegistration = registerEnabled && passwordRegisterEnabled
  const canUseOAuthRegistration = registerEnabled && oauthRegisterEnabled
  const hasWeChatLogin = Boolean(status?.wechat_login)
  const registrationCodeRequired = status?.registration_code_required !== false
  const emailVerificationGateByRegistrationCode = Boolean(
    status?.email_verification_registration_code_gate_enabled
  )

  const wechatQrCodeUrl = useMemo(() => {
    return (
      status?.wechat_qrcode ||
      status?.wechat_qr_code ||
      status?.wechat_qrcode_image_url ||
      status?.wechat_qr_code_image_url ||
      status?.wechat_account_qrcode_image_url ||
      status?.WeChatAccountQRCodeImageURL ||
      status?.data?.wechat_qrcode ||
      status?.data?.WeChatAccountQRCodeImageURL ||
      ''
    )
  }, [status])

  useEffect(() => {
    if (requiresLegalConsent) {
      setAgreedToLegal(false)
    } else {
      setAgreedToLegal(true)
    }
  }, [requiresLegalConsent])

  async function onSubmit(data: z.infer<typeof registerFormSchema>) {
    if (authActionDisabled) {
      toast.error(legalConsentErrorMessage)
      return
    }

    // Validate email verification if required
    if (emailVerificationRequired) {
      if (!data.email) {
        toast.error(t('Please enter your email'))
        return
      }
      if (!verificationCode) {
        toast.error(t('Please enter the verification code'))
        return
      }
    }
    if (registrationCodeRequired && !registrationCode.trim()) {
      toast.error(t('Please enter the registration code'))
      return
    }

    if (!validateTurnstile()) return

    setIsLoading(true)
    try {
      const res = await register({
        username: data.username,
        password: data.password,
        email: data.email || undefined,
        verification_code: verificationCode || undefined,
        aff_code: getAffiliateCode(),
        registration_code: registrationCode.trim() || undefined,
        turnstile: turnstileToken,
      })

      if (res?.success) {
        toast.success(t('Account created! Please sign in'))
        if (redirectTo) {
          setRegistrationSucceeded(true)
          window.setTimeout(() => {
            redirectToLogin(redirectTo)
          }, 800)
          return
        }

        redirectToLogin()
      }
    } catch (_error) {
      // Errors are handled by global interceptor
    } finally {
      setIsLoading(false)
    }
  }

  async function handleSendVerificationCode() {
    if (emailVerificationGateByRegistrationCode && !registrationCode.trim()) {
      toast.error(t('Please enter the registration code'))
      return
    }
    await sendCode(emailValue || '', registrationCode.trim() || undefined)
  }

  const handleOpenWeChatDialog = () => {
    if (authActionDisabled) {
      toast.error(legalConsentErrorMessage)
      return
    }

    setIsWeChatDialogOpen(true)
  }

  const handleWeChatDialogChange = (open: boolean) => {
    setIsWeChatDialogOpen(open)
    if (!open) {
      setWeChatCode('')
      setIsWeChatSubmitting(false)
    }
  }

  async function handleWeChatLogin() {
    if (!wechatCode.trim()) {
      toast.error(t('Please enter the verification code'))
      return
    }

    setIsWeChatSubmitting(true)
    try {
      const res = await wechatLoginByCode(wechatCode)
      if (res?.success) {
        await handleLoginSuccess(res.data as { id?: number } | null)
        toast.success(t('Signed in via WeChat'))
        handleWeChatDialogChange(false)
      } else {
        toast.error(res?.message || t('Login failed'))
      }
    } catch (_error) {
      toast.error(t('Login failed'))
    } finally {
      setIsWeChatSubmitting(false)
    }
  }

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit(onSubmit)}
        className={cn('grid gap-4', className)}
        {...formProps}
      >
        {registrationSucceeded && redirectTo ? (
          <div className='border-border bg-muted/40 grid gap-3 rounded-lg border p-4'>
            <div>
              <p className='font-medium'>{t('Account created')}</p>
              <p className='text-muted-foreground text-sm'>
                {t('Continue authorization for Miaowu OS')}
              </p>
            </div>
            <Button
              type='button'
              className='w-full justify-center'
              render={<Link to='/sign-in' search={{ redirect: redirectTo }} />}
            >
              {t('Continue authorization for Miaowu OS')}
            </Button>
          </div>
        ) : null}

        {canUsePasswordRegistration ? (
          <>
            {/* Username Field */}
            <FormField
              control={form.control}
              name='username'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Username')}</FormLabel>
                  <FormControl>
                    <Input placeholder={t('Enter your username')} {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            {/* Password Field */}
            <FormField
              control={form.control}
              name='password'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Password')}</FormLabel>
                  <FormControl describedBy='sign-up-password-strength'>
                    <PasswordInput
                      placeholder={t('Enter password (8-128 characters)')}
                      maxLength={128}
                      autoComplete='new-password'
                      {...field}
                    />
                  </FormControl>
                  <PasswordStrength
                    id='sign-up-password-strength'
                    value={passwordValue}
                  />
                  <FormMessage />
                </FormItem>
              )}
            />

            {/* Confirm Password Field */}
            <FormField
              control={form.control}
              name='confirmPassword'
              render={({ field, fieldState }) => (
                <FormItem>
                  <FormLabel>{t('Confirm password')}</FormLabel>
                  <FormControl describedBy='sign-up-password-confirmation-status'>
                    <PasswordInput
                      placeholder={t('Confirm password')}
                      autoComplete='new-password'
                      {...field}
                    />
                  </FormControl>
                  <PasswordConfirmationStatus
                    id='sign-up-password-confirmation-status'
                    password={passwordValue}
                    confirmation={confirmationValue}
                    hasFieldError={!!fieldState.error}
                  />
                  <FormMessage />
                </FormItem>
              )}
            />

            {registrationCodeRequired && (
              <FormItem>
                <FormLabel>{t('Registration Code')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={t('Enter your registration code')}
                    value={registrationCode}
                    onChange={(event) =>
                      setRegistrationCode(event.target.value)
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}

            {/* Email Verification Section */}
            {emailVerificationRequired && (
              <>
                {/* Email Field */}
                <FormField
                  control={form.control}
                  name='email'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {t('Email (required for verification)')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          placeholder={t('name@example.com')}
                          type='email'
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {/* Verification Code Field */}
                <div className='flex items-end gap-2'>
                  <div className='flex-1'>
                    <Input
                      placeholder={t('Verification code')}
                      value={verificationCode}
                      onChange={(e) => setVerificationCode(e.target.value)}
                    />
                  </div>
                  <Button
                    variant='outline'
                    type='button'
                    disabled={
                      isLoading || isSendingCode || isActive || !emailValue
                    }
                    onClick={handleSendVerificationCode}
                  >
                    {isActive ? (
                      t('Resend ({{seconds}}s)', { seconds: secondsLeft })
                    ) : isSendingCode ? (
                      <Loader2 className='h-4 w-4 animate-spin' />
                    ) : (
                      t('Send code')
                    )}
                  </Button>
                </div>
              </>
            )}

            {/* Turnstile */}
            {isTurnstileEnabled && (
              <div className='mt-2'>
                <Turnstile
                  siteKey={turnstileSiteKey}
                  onVerify={setTurnstileToken}
                />
              </div>
            )}
          </>
        ) : (
          <div className='border-border bg-muted/40 text-muted-foreground rounded-lg border p-4 text-sm'>
            {registerEnabled
              ? t('Password registration is disabled.')
              : t('Registration is disabled.')}
          </div>
        )}

        <LegalConsent
          status={status}
          checked={agreedToLegal}
          onCheckedChange={setAgreedToLegal}
          className='mt-1'
        />

        {/* Submit Button */}
        {canUsePasswordRegistration && (
          <Button
            type='submit'
            className='mt-2 w-full justify-center gap-2'
            disabled={isLoading || authActionDisabled}
          >
            {isLoading ? <Loader2 className='h-4 w-4 animate-spin' /> : null}
            {t('Create account')}
          </Button>
        )}

        {canUseOAuthRegistration && (
          <OAuthProviders
            status={status}
            disabled={isLoading || authActionDisabled}
            onWeChatLogin={hasWeChatLogin ? handleOpenWeChatDialog : undefined}
            isWeChatLoading={isWeChatSubmitting}
            redirectTo={redirectTo}
            className='pt-2'
          />
        )}
      </form>

      {hasWeChatLogin && (
        <Dialog
          open={isWeChatDialogOpen}
          onOpenChange={handleWeChatDialogChange}
        >
          <DialogContent className='max-w-sm'>
            <DialogHeader className='text-left'>
              <DialogTitle>{t('WeChat sign in')}</DialogTitle>
              <DialogDescription>
                {t(
                  'Scan the QR code to follow the official account and reply with “验证码” to receive your verification code.'
                )}
              </DialogDescription>
            </DialogHeader>

            {wechatQrCodeUrl ? (
              <div className='flex justify-center'>
                <img
                  src={wechatQrCodeUrl}
                  alt={t('WeChat login QR code')}
                  className='h-40 w-40 rounded-md border object-contain'
                />
              </div>
            ) : (
              <p className='text-muted-foreground text-sm'>
                {t('QR code is not configured. Please contact support.')}
              </p>
            )}

            <div className='grid gap-2'>
              <Label htmlFor='wechat-code'>{t('Verification code')}</Label>
              <Input
                id='wechat-code'
                placeholder={t('Enter the verification code')}
                value={wechatCode}
                onChange={(event) => setWeChatCode(event.target.value)}
                autoComplete='one-time-code'
              />
            </div>

            <DialogFooter>
              <Button
                type='button'
                variant='outline'
                onClick={() => handleWeChatDialogChange(false)}
                disabled={isWeChatSubmitting}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                onClick={handleWeChatLogin}
                disabled={
                  isWeChatSubmitting || !wechatCode.trim() || authActionDisabled
                }
                className='gap-2'
              >
                {isWeChatSubmitting ? (
                  <Loader2 className='h-4 w-4 animate-spin' />
                ) : null}
                {t('Confirm')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </Form>
  )
}
