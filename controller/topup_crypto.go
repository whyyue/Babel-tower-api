package controller

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var txHashRegex = regexp.MustCompile(`^0x[0-9a-fA-F]{64}$`)

type CryptoPayRequest struct {
	Amount float64 `json:"amount" binding:"required,gt=0"`
	Token  string  `json:"token" binding:"required"`
}

type CryptoConfirmRequest struct {
	TradeNo       string `json:"trade_no" binding:"required"`
	RefId         uint64 `json:"ref_id"`
	TxHash        string `json:"tx_hash" binding:"required"`
	WalletAddress string `json:"wallet_address" binding:"required"`
}

func RequestCryptoPay(c *gin.Context) {
	if !setting.CryptoTopupEnabled {
		common.ApiErrorMsg(c, "链上充值未启用")
		return
	}

	var req CryptoPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "参数错误")
		return
	}

	token := strings.ToUpper(req.Token)
	if token != "USDT" && token != "USDC" {
		common.ApiErrorMsg(c, "不支持的代币类型")
		return
	}

	if req.Amount < float64(setting.CryptoMinTopUp) {
		common.ApiErrorMsg(c, fmt.Sprintf("充值金额不能小于 %d", setting.CryptoMinTopUp))
		return
	}

	userId := c.GetInt("id")

	paymentMethod := model.PaymentMethodCryptoUSDT
	tokenAddress := setting.UsdtTokenAddress
	if token == "USDC" {
		paymentMethod = model.PaymentMethodCryptoUSDC
		tokenAddress = setting.UsdcTokenAddress
	}

	tradeNo := fmt.Sprintf("CRYPTO-%d-%d-%s", userId, time.Now().Unix(), common.GetRandomString(6))

	// amount in wei (18 decimals): multiply by 10^18 using big.Float for precision
	amountFloat := new(big.Float).SetFloat64(req.Amount)
	exp18 := new(big.Float).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil))
	weiFloat := new(big.Float).Mul(amountFloat, exp18)
	amountWei, _ := weiFloat.Int(nil)

	// Amount stored as int64 cents (millionths) for quota calculation
	amountInt := int64(req.Amount)
	if amountInt == 0 && req.Amount > 0 {
		amountInt = 1
	}

	topUp := &model.TopUp{
		UserId:          userId,
		Amount:          amountInt,
		Money:           req.Amount,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentMethod,
		PaymentProvider: model.PaymentProviderBSC,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	cryptoDeposit := &model.CryptoDeposit{
		TopUpTradeNo:    tradeNo,
		UserId:          userId,
		TokenType:       token,
		TokenAddress:    tokenAddress,
		ContractAddress: setting.DepositContractAddress,
		ChainId:         56,
		AmountWei:       amountWei.String(),
		CreateTime:      time.Now().Unix(),
	}
	if err := model.CreateCryptoTopUp(topUp, cryptoDeposit); err != nil {
		common.SysError(fmt.Sprintf("failed to create crypto topup %s: %v", tradeNo, err))
		common.ApiErrorMsg(c, "创建订单失败")
		return
	}

	common.ApiSuccess(c, gin.H{
		"trade_no":      tradeNo,
		"ref_id":        cryptoDeposit.RefId,
		"contract":      setting.DepositContractAddress,
		"token_address": tokenAddress,
		"amount_wei":    amountWei.String(),
		"chain_id":      56,
	})
}

func ConfirmCryptoTx(c *gin.Context) {
	if !setting.CryptoTopupEnabled {
		common.ApiErrorMsg(c, "链上充值未启用")
		return
	}

	var req CryptoConfirmRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "参数错误")
		return
	}

	if !txHashRegex.MatchString(req.TxHash) {
		common.ApiErrorMsg(c, "交易哈希格式错误")
		return
	}

	userId := c.GetInt("id")

	topUp := model.GetTopUpByTradeNo(req.TradeNo)
	if topUp == nil || topUp.UserId != userId {
		common.ApiErrorMsg(c, "订单不存在")
		return
	}
	if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusFailed {
		common.ApiErrorMsg(c, "订单状态异常")
		return
	}
	if topUp.PaymentProvider != model.PaymentProviderBSC {
		common.ApiErrorMsg(c, "订单类型不匹配")
		return
	}

	var deposit *model.CryptoDeposit
	var err error
	if req.RefId > 0 {
		deposit, err = model.FindCryptoDepositById(int(req.RefId))
	} else {
		deposit, err = model.FindCryptoDepositByTradeNo(req.TradeNo)
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "充值记录不存在")
		} else {
			common.SysError(fmt.Sprintf("failed to query crypto deposit trade_no=%s ref_id=%d: %v", req.TradeNo, req.RefId, err))
			common.ApiErrorMsg(c, "查询充值记录失败，请重试")
		}
		return
	}
	if deposit.TopUpTradeNo != req.TradeNo || deposit.UserId != userId {
		common.ApiErrorMsg(c, "充值记录不匹配")
		return
	}
	if topUp.Status == common.TopUpStatusFailed {
		topUp.Status = common.TopUpStatusPending
		if err := topUp.Update(); err != nil {
			common.ApiErrorMsg(c, "重置订单状态失败")
			return
		}
		deposit.VerifyError = ""
		deposit.Confirmations = 0
	}

	deposit.TxHash = req.TxHash
	deposit.WalletAddress = req.WalletAddress
	if err := deposit.Update(); err != nil {
		common.ApiErrorMsg(c, "更新失败")
		return
	}

	go service.VerifyCryptoDeposit(req.TradeNo, c.ClientIP())

	common.ApiSuccess(c, gin.H{"status": "processing"})
}

func GetCryptoTxStatus(c *gin.Context) {
	tradeNo := c.Query("trade_no")
	if tradeNo == "" {
		common.ApiErrorMsg(c, "参数错误")
		return
	}

	userId := c.GetInt("id")

	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId {
		common.ApiErrorMsg(c, "订单不存在")
		return
	}

	deposit := model.GetCryptoDepositByTradeNo(tradeNo)
	if deposit == nil {
		common.ApiErrorMsg(c, "充值记录不存在")
		return
	}

	status := topUp.Status
	if status == common.TopUpStatusPending && deposit.TxHash != "" && !deposit.Confirmed {
		status = "processing"
	}

	common.ApiSuccess(c, gin.H{
		"status":                 status,
		"tx_hash":                deposit.TxHash,
		"confirmations":          deposit.Confirmations,
		"required_confirmations": setting.CryptoConfirmations,
		"error":                  deposit.VerifyError,
	})
}
