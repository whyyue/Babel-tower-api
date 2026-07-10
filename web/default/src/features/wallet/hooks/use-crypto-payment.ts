import { useState, useCallback, useRef, useEffect } from 'react'
import { BrowserProvider, AbiCoder } from 'ethers'
import i18next from 'i18next'
import { toast } from 'sonner'
import {
  requestCryptoPay,
  confirmCryptoTx,
  getCryptoTxStatus,
  isApiSuccess,
} from '../api'
import type { CryptoPaymentResponse, CryptoTxStatus } from '../types'

const BSC_CHAIN_ID = '0x38'

// Minimal EIP-1193 provider interface
interface EIP1193Provider {
  request(args: { method: string; params?: unknown[] }): Promise<unknown>
}

export type CryptoStep =
  | 'idle'
  | 'creating_order'
  | 'connect_wallet'
  | 'switching_network'
  | 'approving'
  | 'depositing'
  | 'confirming'
  | 'success'
  | 'failed'

export interface CryptoPaymentState {
  step: CryptoStep
  order: CryptoPaymentResponse | null
  txHash: string
  walletAddress: string
  status: CryptoTxStatus | null
  error: string
}

const initialState: CryptoPaymentState = {
  step: 'idle',
  order: null,
  txHash: '',
  walletAddress: '',
  status: null,
  error: '',
}

export function useCryptoPayment() {
  const [state, setState] = useState<CryptoPaymentState>(initialState)
  const [dialogOpen, setDialogOpen] = useState(false)
  const pollingRef = useRef<ReturnType<typeof setInterval> | null>(null)
  const abortRef = useRef(false)
  const busyRef = useRef(false)

  const stopPolling = useCallback(() => {
    if (pollingRef.current) {
      clearInterval(pollingRef.current)
      pollingRef.current = null
    }
  }, [])

  useEffect(() => {
    return () => {
      stopPolling()
    }
  }, [stopPolling])

  const reset = useCallback(() => {
    stopPolling()
    abortRef.current = true
    busyRef.current = false
    setState(initialState)
  }, [stopPolling])

  const handleClose = useCallback(
    (open: boolean) => {
      if (!open) {
        if (
          state.step === 'confirming' ||
          state.step === 'approving' ||
          state.step === 'depositing'
        ) {
          return
        }
        reset()
      }
      setDialogOpen(open)
    },
    [state.step, reset]
  )

  const startCryptoPayment = useCallback(
    async (amount: number, token: 'USDT' | 'USDC') => {
      abortRef.current = false
      setState({ ...initialState, step: 'creating_order' })
      setDialogOpen(true)

      try {
        const response = await requestCryptoPay({ amount, token })
        if (!isApiSuccess(response) || !response.data) {
          const msg =
            typeof response.data === 'string'
              ? response.data
              : response.message || i18next.t('Failed to create order')
          setState((s) => ({ ...s, step: 'failed', error: String(msg) }))
          return
        }
        setState((s) => ({
          ...s,
          step: 'connect_wallet',
          order: response.data!,
        }))
      } catch {
        setState((s) => ({
          ...s,
          step: 'failed',
          error: i18next.t('Failed to create order'),
        }))
      }
    },
    []
  )

  const connectAndDeposit = useCallback(
    async (token: 'USDT' | 'USDC') => {
      const order = state.order
      if (!order) return
      if (busyRef.current) return
      busyRef.current = true

      const rawEthereum = (window as unknown as { ethereum?: EIP1193Provider })
        .ethereum
      if (!rawEthereum) {
        busyRef.current = false
        setState((s) => ({
          ...s,
          step: 'failed',
          error: i18next.t('MetaMask not detected. Please install MetaMask.'),
        }))
        return
      }

      // When multiple wallets are installed, find MetaMask specifically
      let ethereum: EIP1193Provider = rawEthereum
      const providers = (rawEthereum as unknown as { providers?: EIP1193Provider[] }).providers
      if (providers && providers.length > 0) {
        const metamask = providers.find(
          (p) => (p as unknown as { isMetaMask?: boolean }).isMetaMask
        )
        if (metamask) ethereum = metamask
      }

      try {
        // ---- All wallet interactions use raw EIP-1193 ethereum.request() ----
        // This bypasses ethers.js BrowserProvider middleware entirely,
        // avoiding "duplicate call detected" in TP Wallet / OKX Wallet.

        // 1. Request accounts
        setState((s) => ({ ...s, step: 'connect_wallet' }))
        const accounts = (await ethereum.request({
          method: 'eth_requestAccounts',
        })) as string[]
        const walletAddress = accounts[0]
        setState((s) => ({ ...s, walletAddress }))

        // 2. Switch to BSC
        setState((s) => ({ ...s, step: 'switching_network' }))
        try {
          await ethereum.request({
            method: 'wallet_switchEthereumChain',
            params: [{ chainId: BSC_CHAIN_ID }],
          })
        } catch (switchError: unknown) {
          const code = (switchError as { code?: number }).code
          if (code === 4902) {
            await ethereum.request({
              method: 'wallet_addEthereumChain',
              params: [
                {
                  chainId: BSC_CHAIN_ID,
                  chainName: 'BNB Smart Chain',
                  nativeCurrency: {
                    name: 'BNB',
                    symbol: 'BNB',
                    decimals: 18,
                  },
                  rpcUrls: ['https://bsc-dataseed.binance.org/'],
                  blockExplorerUrls: ['https://bscscan.com/'],
                },
              ],
            })
          } else {
            throw switchError
          }
        }

        if (abortRef.current) {
          busyRef.current = false
          return
        }

        // Wait for wallet to settle after chain switch
        await new Promise((r) => setTimeout(r, 600))

        // 3. Approve - encode calldata manually, send via raw request
        setState((s) => ({ ...s, step: 'approving' }))
        const abiCoder = AbiCoder.defaultAbiCoder()
        const approveData =
          '0x095ea7b3' +
          abiCoder
            .encode(
              ['address', 'uint256'],
              [order.contract, order.amount_wei]
            )
            .slice(2)

        const approveTxHash = (await ethereum.request({
          method: 'eth_sendTransaction',
          params: [
            {
              from: walletAddress,
              to: order.token_address,
              data: approveData,
            },
          ],
        })) as string

        // Use a fresh BrowserProvider ONLY for waitForTransaction (read-only)
        const readProvider = new BrowserProvider(
          ethereum as ConstructorParameters<typeof BrowserProvider>[0]
        )
        await readProvider.waitForTransaction(approveTxHash)

        if (abortRef.current) {
          busyRef.current = false
          return
        }

        // 4. Deposit - encode calldata manually, send via raw request
        setState((s) => ({ ...s, step: 'depositing' }))
        // Function selectors: depositUSDT(uint256,uint256) / depositUSDC(uint256,uint256)
        const depositSig =
          token === 'USDT' ? '0x0a553dcb' : '0xe740010f'
        const depositData =
          depositSig +
          abiCoder
            .encode(
              ['uint256', 'uint256'],
              [order.amount_wei, order.ref_id]
            )
            .slice(2)

        const depositTxHash = (await ethereum.request({
          method: 'eth_sendTransaction',
          params: [
            {
              from: walletAddress,
              to: order.contract,
              data: depositData,
            },
          ],
        })) as string

        const receipt = await readProvider.waitForTransaction(depositTxHash)
        const txHash: string = receipt!.hash

        setState((s) => ({ ...s, step: 'confirming', txHash }))

        // 5. Submit tx to backend
        const confirmResponse = await confirmCryptoTx(
          order.trade_no,
          order.ref_id,
          txHash,
          walletAddress
        )
        if (!isApiSuccess(confirmResponse)) {
          setState((s) => ({
            ...s,
            step: 'failed',
            error:
              (typeof confirmResponse.data === 'string'
                ? confirmResponse.data
                : confirmResponse.message) ||
              i18next.t('Failed to submit transaction'),
          }))
          busyRef.current = false
          return
        }

        // 6. Poll status
        pollingRef.current = setInterval(async () => {
          try {
            const statusResponse = await getCryptoTxStatus(order.trade_no)
            if (isApiSuccess(statusResponse) && statusResponse.data) {
              const statusData = statusResponse.data as CryptoTxStatus
              setState((s) => ({ ...s, status: statusData }))

              if (statusData.status === 'success') {
                stopPolling()
                setState((s) => ({ ...s, step: 'success' }))
                toast.success(i18next.t('Deposit confirmed successfully!'))
              } else if (statusData.status === 'failed') {
                stopPolling()
                setState((s) => ({
                  ...s,
                  step: 'failed',
                  error: statusData.error || i18next.t('Verification failed'),
                }))
              }
            }
          } catch {
            // polling errors are non-fatal
          }
        }, 5000)
      } catch (err: unknown) {
        const code = (err as { code?: number | string }).code
        if (code === 4001 || code === 'ACTION_REJECTED') {
          setState((s) => ({
            ...s,
            step: 'failed',
            error: i18next.t('Transaction rejected by user'),
          }))
        } else {
          const message =
            (err as { reason?: string }).reason ||
            (err as { message?: string }).message ||
            i18next.t('Transaction failed')
          setState((s) => ({ ...s, step: 'failed', error: String(message) }))
        }
      } finally {
        busyRef.current = false
      }
    },
    [state.order, stopPolling]
  )

  return {
    cryptoState: state,
    cryptoDialogOpen: dialogOpen,
    setCryptoDialogOpen: handleClose,
    startCryptoPayment,
    connectAndDeposit,
    resetCrypto: reset,
  }
}
