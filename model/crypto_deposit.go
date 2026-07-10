package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type CryptoDeposit struct {
	Id              int    `json:"id" gorm:"primaryKey"`
	TopUpTradeNo    string `json:"topup_trade_no" gorm:"type:varchar(255);uniqueIndex"`
	UserId          int    `json:"user_id" gorm:"index"`
	TxHash          string `json:"tx_hash" gorm:"type:varchar(100);index"`
	WalletAddress   string `json:"wallet_address" gorm:"type:varchar(50)"`
	TokenType       string `json:"token_type" gorm:"type:varchar(10)"`
	TokenAddress    string `json:"token_address" gorm:"type:varchar(50)"`
	ContractAddress string `json:"contract_address" gorm:"type:varchar(50)"`
	ChainId         int    `json:"chain_id"`
	AmountWei       string `json:"amount_wei" gorm:"type:varchar(80)"`
	RefId           uint64 `json:"ref_id"`
	Confirmations   int    `json:"confirmations"`
	Confirmed       bool   `json:"confirmed"`
	VerifyError     string `json:"verify_error" gorm:"type:varchar(500)"`
	CreateTime      int64  `json:"create_time"`
	ConfirmTime     int64  `json:"confirm_time"`
}

func (d *CryptoDeposit) Insert() error {
	return DB.Create(d).Error
}

func (d *CryptoDeposit) Update() error {
	return DB.Save(d).Error
}

func CreateCryptoTopUp(topUp *TopUp, deposit *CryptoDeposit) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(topUp).Error; err != nil {
			return err
		}
		if err := tx.Create(deposit).Error; err != nil {
			return err
		}
		deposit.RefId = uint64(deposit.Id)
		return tx.Model(deposit).Update("ref_id", deposit.RefId).Error
	})
}

func FindCryptoDepositByTradeNo(tradeNo string) (*CryptoDeposit, error) {
	var deposit CryptoDeposit
	err := DB.Where("top_up_trade_no = ?", tradeNo).First(&deposit).Error
	if err != nil {
		return nil, err
	}
	return &deposit, nil
}

func GetCryptoDepositByTradeNo(tradeNo string) *CryptoDeposit {
	deposit, err := FindCryptoDepositByTradeNo(tradeNo)
	if err != nil {
		common.SysError(fmt.Sprintf("failed to query crypto deposit by trade number %s: %v", tradeNo, err))
		return nil
	}
	return deposit
}

func FindCryptoDepositById(id int) (*CryptoDeposit, error) {
	var deposit CryptoDeposit
	err := DB.Where("id = ?", id).First(&deposit).Error
	if err != nil {
		return nil, err
	}
	return &deposit, nil
}

func GetCryptoDepositById(id int) *CryptoDeposit {
	deposit, err := FindCryptoDepositById(id)
	if err != nil {
		common.SysError(fmt.Sprintf("failed to query crypto deposit by id %d: %v", id, err))
		return nil
	}
	return deposit
}

func RechargeCrypto(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Set("gorm:query_option", "FOR UPDATE").Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderBSC {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		dAmount := decimal.NewFromFloat(topUp.Money)
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quotaToAdd = int(dAmount.Mul(dQuotaPerUnit).IntPart())
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := tx.Model(&User{}).Where("id = ?", topUp.UserId).Update("quota", gorm.Expr("quota + ?", quotaToAdd)).Error; err != nil {
			return err
		}

		if err := tx.Model(&CryptoDeposit{}).Where("top_up_trade_no = ?", tradeNo).Updates(map[string]interface{}{
			"confirmed":    true,
			"confirm_time": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		common.SysError("crypto topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if quotaToAdd > 0 {
		RecordTopupLog(topUp.UserId, fmt.Sprintf("链上充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money), callerIp, topUp.PaymentMethod, PaymentProviderBSC)
	}

	return nil
}
