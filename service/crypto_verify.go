package service

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

const depositABI = `[{"type":"event","name":"USDTDeposited","inputs":[{"name":"user","type":"address","indexed":true},{"name":"id","type":"uint256","indexed":false},{"name":"refId","type":"uint256","indexed":false},{"name":"amount","type":"uint256","indexed":false}],"anonymous":false},{"type":"event","name":"USDCDeposited","inputs":[{"name":"user","type":"address","indexed":true},{"name":"id","type":"uint256","indexed":false},{"name":"refId","type":"uint256","indexed":false},{"name":"amount","type":"uint256","indexed":false}],"anonymous":false}]`

func VerifyCryptoDeposit(tradeNo string, callerIp string) {
	deposit := model.GetCryptoDepositByTradeNo(tradeNo)
	if deposit == nil {
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		return
	}

	maxRetries := 30
	retryInterval := 10 * time.Second

	var verifyErr string
	defer func() {
		if verifyErr != "" {
			markFailed(deposit, topUp, verifyErr)
		}
	}()

	client, err := ethclient.Dial(setting.BscRpcUrl)
	if err != nil {
		verifyErr = fmt.Sprintf("连接 RPC 失败: %v", err)
		return
	}
	defer client.Close()

	txHash := ethcommon.HexToHash(deposit.TxHash)

	var confirmed bool
	for i := 0; i < maxRetries; i++ {
		if i > 0 {
			time.Sleep(retryInterval)
		}

		receipt, err := client.TransactionReceipt(context.Background(), txHash)
		if err != nil {
			continue
		}

		if receipt.Status != 1 {
			verifyErr = "链上交易失败"
			return
		}

		contractAddr := ethcommon.HexToAddress(setting.DepositContractAddress)
		if !strings.EqualFold(receipt.ContractAddress.Hex(), contractAddr.Hex()) {
			toAddr := receipt.Logs[0].Address
			if len(receipt.Logs) == 0 {
				verifyErr = "交易日志为空"
				return
			}
			_ = toAddr
		}

		parsedABI, err := abi.JSON(strings.NewReader(depositABI))
		if err != nil {
			verifyErr = fmt.Sprintf("ABI 解析失败: %v", err)
			return
		}

		var eventName string
		if deposit.TokenType == "USDT" {
			eventName = "USDTDeposited"
		} else {
			eventName = "USDCDeposited"
		}

		eventSig := parsedABI.Events[eventName].ID

		var foundEvent bool
		for _, vLog := range receipt.Logs {
			if !strings.EqualFold(vLog.Address.Hex(), contractAddr.Hex()) {
				continue
			}
			if len(vLog.Topics) < 1 || vLog.Topics[0] != eventSig {
				continue
			}

			eventData := make(map[string]interface{})
			if err := parsedABI.UnpackIntoMap(eventData, eventName, vLog.Data); err != nil {
				continue
			}

			eventRefId, ok := eventData["refId"].(*big.Int)
			if !ok {
				continue
			}
			eventAmount, ok := eventData["amount"].(*big.Int)
			if !ok {
				continue
			}

			expectedRefId := new(big.Int).SetUint64(deposit.RefId)
			if eventRefId.Cmp(expectedRefId) != 0 {
				verifyErr = fmt.Sprintf("refId 不匹配: 链上=%s 预期=%s", eventRefId.String(), expectedRefId.String())
				return
			}

			expectedAmount := new(big.Int)
			expectedAmount.SetString(deposit.AmountWei, 10)
			if eventAmount.Cmp(expectedAmount) != 0 {
				verifyErr = fmt.Sprintf("金额不匹配: 链上=%s 预期=%s", eventAmount.String(), expectedAmount.String())
				return
			}

			foundEvent = true
			break
		}

		if !foundEvent {
			continue
		}

		latestBlock, err := client.BlockNumber(context.Background())
		if err != nil {
			continue
		}

		confirmations := int(latestBlock - receipt.BlockNumber.Uint64())
		deposit.Confirmations = confirmations
		_ = deposit.Update()

		if confirmations >= setting.CryptoConfirmations {
			confirmed = true
			break
		}
	}

	if !confirmed {
		if verifyErr == "" {
			verifyErr = "确认超时"
		}
		return
	}

	common.LockOrder(tradeNo)
	defer common.UnlockOrder(tradeNo)

	if err := model.RechargeCrypto(tradeNo, callerIp); err != nil {
		common.SysError("crypto recharge failed: " + err.Error())
	}
}

func markFailed(deposit *model.CryptoDeposit, topUp *model.TopUp, reason string) {
	deposit.VerifyError = reason
	_ = deposit.Update()
	topUp.Status = common.TopUpStatusFailed
	_ = topUp.Update()
}
