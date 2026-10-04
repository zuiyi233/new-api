import { useTranslation } from 'react-i18next'
import { Turnstile } from '@/components/turnstile'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

interface LotteryTurnstileDialogProps {
  open: boolean
  siteKey: string
  widgetKey: number
  onOpenChange: (open: boolean) => void
  onVerify: (token: string) => void
  onExpire: () => void
}

export function LotteryTurnstileDialog(props: LotteryTurnstileDialogProps) {
  const { t } = useTranslation()

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='sm:max-w-md'>
        <DialogHeader>
          <DialogTitle>{t('Security Check')}</DialogTitle>
        </DialogHeader>
        <div className='text-muted-foreground text-sm'>
          {t('Please complete the security check to continue.')}
        </div>
        <div className='flex justify-center py-4'>
          <Turnstile
            key={props.widgetKey}
            siteKey={props.siteKey}
            onVerify={props.onVerify}
            onExpire={props.onExpire}
          />
        </div>
      </DialogContent>
    </Dialog>
  )
}
