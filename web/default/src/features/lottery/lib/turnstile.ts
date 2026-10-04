export interface LotteryTurnstileProps {
  turnstileEnabled: boolean
  turnstileSiteKey: string
}

export function shouldTriggerTurnstileChallenge(
  turnstileEnabled: boolean,
  message?: string
): boolean {
  if (!turnstileEnabled) return false
  if (typeof message !== 'string') return true
  return message.includes('Turnstile')
}
