import {
  Loader2,
  CheckCircle2,
  XCircle,
  Wallet,
  ArrowRightLeft,
  Shield,
  ExternalLink,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Progress } from '@/components/ui/progress'
import type { CryptoPaymentState, CryptoStep } from '../../hooks/use-crypto-payment'

interface CryptoPaymentDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  state: CryptoPaymentState
  token: 'USDT' | 'USDC'
  amount: number
  onConnect: () => void
  onClose: () => void
}

const STEPS: CryptoStep[] = [
  'connect_wallet',
  'approving',
  'depositing',
  'confirming',
]

function getStepIndex(step: CryptoStep): number {
  if (step === 'creating_order') return -1
  if (step === 'switching_network') return 0
  const idx = STEPS.indexOf(step)
  return idx >= 0 ? idx : STEPS.length
}

function StepIndicator({
  label,
  icon,
  active,
  completed,
}: {
  label: string
  icon: React.ReactNode
  active: boolean
  completed: boolean
}) {
  return (
    <div
      className={`flex items-center gap-2 rounded-lg border p-3 transition-colors ${
        completed
          ? 'border-green-500/30 bg-green-500/5'
          : active
            ? 'border-foreground/20 bg-foreground/5'
            : 'border-muted bg-muted/30 opacity-50'
      }`}
    >
      <div className='flex-shrink-0'>
        {completed ? (
          <CheckCircle2 className='h-5 w-5 text-green-500' />
        ) : active ? (
          <Loader2 className='h-5 w-5 animate-spin' />
        ) : (
          <span className='text-muted-foreground'>{icon}</span>
        )}
      </div>
      <span
        className={`text-sm ${completed ? 'text-green-600' : active ? 'font-medium' : 'text-muted-foreground'}`}
      >
        {label}
      </span>
    </div>
  )
}

export function CryptoPaymentDialog({
  open,
  onOpenChange,
  state,
  token,
  amount,
  onConnect,
  onClose,
}: CryptoPaymentDialogProps) {
  const { t } = useTranslation()
  const currentStepIdx = getStepIndex(state.step)
  const isTerminal = state.step === 'success' || state.step === 'failed'
  const confirmations = state.status?.confirmations ?? 0
  const requiredConfirmations = state.status?.required_confirmations ?? 15
  const confirmProgress =
    requiredConfirmations > 0
      ? Math.min((confirmations / requiredConfirmations) * 100, 100)
      : 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'>
        <DialogHeader>
          <DialogTitle className='text-xl font-semibold'>
            {t('Crypto Deposit')} - {token} (BSC)
          </DialogTitle>
          <DialogDescription>
            {t('Deposit {{amount}} {{token}} via BNB Smart Chain', {
              amount,
              token,
            })}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-3 py-3'>
          {state.step === 'creating_order' && (
            <div className='flex items-center justify-center gap-2 py-8'>
              <Loader2 className='h-6 w-6 animate-spin' />
              <span className='text-muted-foreground'>
                {t('Creating order...')}
              </span>
            </div>
          )}

          {state.step !== 'creating_order' &&
            state.step !== 'success' &&
            state.step !== 'failed' && (
              <>
                <StepIndicator
                  label={t('Connect Wallet')}
                  icon={<Wallet className='h-5 w-5' />}
                  active={
                    state.step === 'connect_wallet' ||
                    state.step === 'switching_network'
                  }
                  completed={currentStepIdx > 0}
                />
                <StepIndicator
                  label={t('Approve {{token}}', { token })}
                  icon={<Shield className='h-5 w-5' />}
                  active={state.step === 'approving'}
                  completed={currentStepIdx > 1}
                />
                <StepIndicator
                  label={t('Deposit {{token}}', { token })}
                  icon={<ArrowRightLeft className='h-5 w-5' />}
                  active={state.step === 'depositing'}
                  completed={currentStepIdx > 2}
                />
                <StepIndicator
                  label={t('Waiting for Confirmation')}
                  icon={<CheckCircle2 className='h-5 w-5' />}
                  active={state.step === 'confirming'}
                  completed={false}
                />

                {state.step === 'confirming' && (
                  <div className='space-y-2 rounded-lg border p-3'>
                    <div className='flex items-center justify-between text-sm'>
                      <span className='text-muted-foreground'>
                        {t('Block Confirmations')}
                      </span>
                      <span className='font-mono font-medium'>
                        {confirmations} / {requiredConfirmations}
                      </span>
                    </div>
                    <Progress value={confirmProgress} className='h-2' />
                  </div>
                )}
              </>
            )}

          {state.step === 'success' && (
            <div className='flex flex-col items-center gap-3 py-6'>
              <CheckCircle2 className='h-12 w-12 text-green-500' />
              <p className='text-lg font-semibold'>
                {t('Deposit Successful!')}
              </p>
              <p className='text-muted-foreground text-sm'>
                {t('{{amount}} {{token}} has been credited to your account.', {
                  amount,
                  token,
                })}
              </p>
              {state.txHash && (
                <a
                  href={`https://bscscan.com/tx/${state.txHash}`}
                  target='_blank'
                  rel='noopener noreferrer'
                  className='text-muted-foreground inline-flex items-center gap-1 text-xs hover:underline'
                >
                  {t('View on BscScan')}
                  <ExternalLink className='h-3 w-3' />
                </a>
              )}
            </div>
          )}

          {state.step === 'failed' && (
            <div className='flex flex-col items-center gap-3 py-6'>
              <XCircle className='h-12 w-12 text-red-500' />
              <p className='text-lg font-semibold'>{t('Deposit Failed')}</p>
              <p className='text-muted-foreground max-w-sm text-center text-sm'>
                {state.error}
              </p>
              {state.txHash && (
                <a
                  href={`https://bscscan.com/tx/${state.txHash}`}
                  target='_blank'
                  rel='noopener noreferrer'
                  className='text-muted-foreground inline-flex items-center gap-1 text-xs hover:underline'
                >
                  {t('View on BscScan')}
                  <ExternalLink className='h-3 w-3' />
                </a>
              )}
            </div>
          )}
        </div>

        <DialogFooter className='grid grid-cols-1 gap-2'>
          {state.step === 'connect_wallet' && (
            <Button onClick={onConnect}>{t('Connect MetaMask')}</Button>
          )}
          {isTerminal && (
            <Button variant='outline' onClick={onClose}>
              {t('Close')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
