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
import { Sparkles } from 'lucide-react'
import { motion, AnimatePresence } from 'motion/react'
import { useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { formatQuotaWithCurrency } from '@/lib/currency'

import { playLottery, type LotteryPrize, type LotteryTypeInfo } from '../api'
import { localizeLotteryPrizeName } from '../lib/i18n'
import {
  getPrizeOutcomeSummary,
  getPrizeRangeLabel,
  getPrizeResultTitle,
} from '../lib/result'
import {
  shouldTriggerTurnstileChallenge,
  type LotteryTurnstileProps,
} from '../lib/turnstile'
import { LotteryTurnstileDialog } from './lottery-turnstile-dialog'

interface SmashEggProps extends LotteryTurnstileProps {
  typeInfo: LotteryTypeInfo
  onPlayComplete: () => void
}

const EGG_COLORS = ['#FFD700', '#C0C0C0', '#CD7F32', '#45B7D1', '#96CEB4']

function getEggAnimateState(
  isSelected: boolean,
  smashing: boolean,
  smashed: boolean
) {
  if (isSelected && smashing) {
    return {
      scale: [1, 1.2, 0.8, 1.1, 0],
      rotate: [0, -10, 10, -5, 15],
    }
  }
  if (isSelected && smashed) {
    return { scale: 0, opacity: 0 }
  }
  return {}
}

export function SmashEgg({
  typeInfo,
  turnstileEnabled,
  turnstileSiteKey,
  onPlayComplete,
}: SmashEggProps) {
  const { t } = useTranslation()
  const [selectedEgg, setSelectedEgg] = useState<number | null>(null)
  const [smashing, setSmashing] = useState(false)
  const [smashed, setSmashed] = useState(false)
  const [result, setResult] = useState<LotteryPrize | null>(null)
  const [quotaAwarded, setQuotaAwarded] = useState(0)
  const [showResult, setShowResult] = useState(false)
  const [pendingEggIndex, setPendingEggIndex] = useState<number | null>(null)
  const [turnstileModalVisible, setTurnstileModalVisible] = useState(false)
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)

  const eggs = typeInfo.prizes.slice(0, 5).map((prize, i) => ({
    id: i,
    color: EGG_COLORS[i % EGG_COLORS.length],
    prize,
  }))

  const handleSelectEgg = useCallback(
    async (eggIndex: number, token?: string) => {
      const resolvedEggIndex = token ? pendingEggIndex : eggIndex
      if (resolvedEggIndex === null) {
        return
      }

      if (!token) {
        if (smashing || smashed) return
        if (!typeInfo.is_unlocked) {
          toast.error(
            t('This game is locked. Complete the requirements to unlock.')
          )
          return
        }
        if (typeInfo.remaining === 0) {
          toast.error(t('No remaining plays today'))
          return
        }

        setPendingEggIndex(eggIndex)
        setSmashing(true)
      }

      try {
        const res = await playLottery(typeInfo.type, token)
        if (res.success && res.data?.prize) {
          if (token) {
            setTurnstileModalVisible(false)
            setSmashing(true)
          }
          setSelectedEgg(resolvedEggIndex)
          setResult(res.data.prize)
          setQuotaAwarded(res.data.quota_awarded)
          setTimeout(() => {
            setSmashed(true)
            setSmashing(false)
            setShowResult(true)
            setPendingEggIndex(null)
            onPlayComplete()
          }, 800)
          return
        }

        if (
          !token &&
          shouldTriggerTurnstileChallenge(turnstileEnabled, res.message)
        ) {
          if (!turnstileSiteKey) {
            toast.error(t('Turnstile is enabled but site key is empty.'))
            setPendingEggIndex(null)
            setSmashing(false)
            return
          }
          setTurnstileModalVisible(true)
          setSmashing(false)
          return
        }

        if (
          token &&
          shouldTriggerTurnstileChallenge(turnstileEnabled, res.message)
        ) {
          setTurnstileWidgetKey((value) => value + 1)
        }

        setPendingEggIndex(null)
        setSmashing(false)
        setSelectedEgg(null)
        toast.error(res.message || t('Lottery play failed'))
      } catch {
        setPendingEggIndex(null)
        setSmashing(false)
        setSelectedEgg(null)
        toast.error(t('Lottery play failed'))
      }
    },
    [
      onPlayComplete,
      pendingEggIndex,
      smashed,
      smashing,
      t,
      turnstileEnabled,
      turnstileSiteKey,
      typeInfo,
    ]
  )

  const handleReset = useCallback(() => {
    setSelectedEgg(null)
    setSmashing(false)
    setSmashed(false)
    setResult(null)
    setShowResult(false)
  }, [])

  return (
    <div className='flex flex-col items-center gap-6'>
      <LotteryTurnstileDialog
        open={turnstileModalVisible}
        siteKey={turnstileSiteKey}
        widgetKey={turnstileWidgetKey}
        onOpenChange={(open) => {
          setTurnstileModalVisible(open)
          if (!open) {
            setPendingEggIndex(null)
            setTurnstileWidgetKey((value) => value + 1)
          }
        }}
        onVerify={(token) => {
          if (pendingEggIndex !== null) {
            handleSelectEgg(pendingEggIndex, token)
          }
        }}
        onExpire={() => {
          setTurnstileWidgetKey((value) => value + 1)
        }}
      />
      <div className='grid grid-cols-3 gap-4 sm:grid-cols-5'>
        {eggs.map((egg, index) => {
          const isSelected = selectedEgg === index
          const isSmashedEgg = isSelected && smashed

          return (
            <motion.button
              key={egg.id}
              onClick={() => handleSelectEgg(index)}
              disabled={smashing || smashed}
              className='group relative flex flex-col items-center'
              whileHover={!smashing && !smashed ? { scale: 1.1, y: -5 } : {}}
              whileTap={!smashing && !smashed ? { scale: 0.95 } : {}}
            >
              <motion.div
                animate={getEggAnimateState(isSelected, smashing, smashed)}
                transition={{ duration: 0.8 }}
                className='relative'
              >
                <div
                  className='flex h-20 w-16 items-center justify-center rounded-t-[40%] rounded-b-[50%] shadow-lg sm:h-24 sm:w-20'
                  style={{
                    background: `linear-gradient(135deg, ${egg.color}CC, ${egg.color})`,
                  }}
                >
                  <div className='absolute top-2 left-1 h-3 w-5 rounded-full bg-white/30' />
                  <div className='flex h-8 w-6 items-center justify-center rounded-full bg-white/20'>
                    <span className='text-lg'>🥚</span>
                  </div>
                </div>
              </motion.div>

              {isSmashedEgg && (
                <motion.div
                  initial={{ scale: 0 }}
                  animate={{ scale: [0, 1.5, 1] }}
                  className='absolute inset-0 flex items-center justify-center'
                >
                  <div className='text-2xl'>💥</div>
                </motion.div>
              )}

              <motion.div
                className='mt-1 text-xs font-medium opacity-0 transition-opacity group-hover:opacity-100'
                style={{ color: egg.color }}
              >
                {localizeLotteryPrizeName(t, egg.prize)}
              </motion.div>
            </motion.button>
          )
        })}
      </div>

      <div className='flex flex-col items-center gap-2'>
        {!smashed && (
          <p className='text-muted-foreground text-sm'>
            {smashing ? t('Smashing...') : t('Tap an egg to smash it!')}
          </p>
        )}
        {typeInfo.daily_limit > 0 && (
          <p className='text-muted-foreground text-sm'>
            {t('Remaining today')}: {Math.max(typeInfo.remaining, 0)}/
            {typeInfo.daily_limit}
          </p>
        )}
      </div>

      <AnimatePresence>
        {showResult && result && (
          <motion.div
            initial={{ opacity: 0, scale: 0.5, y: 30 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.8 }}
            transition={{ type: 'spring', stiffness: 300, damping: 20 }}
            className='flex flex-col items-center gap-3 rounded-2xl border-2 border-amber-400/50 bg-gradient-to-b from-amber-50 to-orange-50 p-6 shadow-xl dark:from-amber-950/30 dark:to-orange-950/30'
          >
            <motion.div
              animate={{ rotate: [0, -10, 10, -10, 0], scale: [1, 1.2, 1] }}
              transition={{ duration: 0.6, repeat: 2 }}
            >
              <Sparkles className='h-8 w-8 text-amber-500' />
            </motion.div>
            <h3 className='text-lg font-bold text-amber-700 dark:text-amber-400'>
              {getPrizeResultTitle(t, result)}
            </h3>
            <p className='text-2xl font-black text-amber-600 dark:text-amber-300'>
              +
              {formatQuotaWithCurrency(quotaAwarded, {
                digitsLarge: 4,
                digitsSmall: 6,
                minimumNonZero: 0.000001,
              })}
            </p>
            <p className='text-muted-foreground text-sm'>
              {getPrizeOutcomeSummary(t, result)}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t('Configured range')}: {getPrizeRangeLabel(t, result)}
            </p>
            <Button
              variant='outline'
              size='sm'
              className='rounded-full'
              onClick={handleReset}
            >
              {t('Play Again')}
            </Button>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  )
}
