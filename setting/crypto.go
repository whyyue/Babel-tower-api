package setting

import (
	"os"
	"strconv"
	"strings"
)

var (
	CryptoTopupEnabled     bool
	BscRpcUrl              string = "https://bsc-dataseed.binance.org/"
	DepositContractAddress string = "0x2aDcc3f28fcDfaF991e47443e71e7D1B491E64f8"
	UsdtTokenAddress       string = "0x55d398326f99059fF775485246999027B3197955"
	UsdcTokenAddress       string = "0x8AC76a51cc950d9822D68b83fE1Ad97B32Cd580d"
	CryptoMinTopUp         int    = 0
	CryptoConfirmations    int    = 15
)

func InitCryptoSettingsFromEnv() {
	if value := strings.TrimSpace(os.Getenv("CRYPTO_TOPUP_ENABLED")); value != "" {
		CryptoTopupEnabled, _ = strconv.ParseBool(value)
	}
	if value := strings.TrimSpace(os.Getenv("BSC_RPC_URL")); value != "" {
		BscRpcUrl = value
	}
	if value := strings.TrimSpace(os.Getenv("DEPOSIT_CONTRACT_ADDRESS")); value != "" {
		DepositContractAddress = value
	}
	if value := strings.TrimSpace(os.Getenv("USDT_TOKEN_ADDRESS")); value != "" {
		UsdtTokenAddress = value
	}
	if value := strings.TrimSpace(os.Getenv("USDC_TOKEN_ADDRESS")); value != "" {
		UsdcTokenAddress = value
	}
	if value := strings.TrimSpace(os.Getenv("CRYPTO_MIN_TOPUP")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			CryptoMinTopUp = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("CRYPTO_CONFIRMATIONS")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed >= 0 {
			CryptoConfirmations = parsed
		}
	}
}
