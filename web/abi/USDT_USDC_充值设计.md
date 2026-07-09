# USDT/USDC 链上充值设计文档

## 1. 背景

Babel Tower 项目（AI API 网关）现有 Epay、Stripe、Creem、Waffo 等法币充值方式。现需新增 **BSC 链上 USDT/USDC 充值**，对接已部署的 `Deposit_RedHarbor` 合约。

### 合约信息（BSC 主网）

| 项目 | 地址 |
|------|------|
| Deposit 合约 | `0x2aDcc3f28fcDfaF991e47443e71e7D1B491E64f8` |
| USDT Token | `0x55d398326f99059fF775485246999027B3197955` |
| USDC Token | `0x8AC76a51cc950d9822D68b83fE1Ad97B32Cd580d` |
| BSC RPC | `https://rpc.nodeflare.app/bnb/public` |

### 合约核心逻辑

```
depositUSDT(amount, refId) → 用户 approve + 转账到 collector，链上记录 DepositRecord
depositUSDC(amount, refId) → 同上
```

- `refId`：后端充值订单 ID，用于链上与链下对账
- `amount`：充值金额（USDT/USDC 均为 18 位精度，BSC 上）
- 合约将代币直接转给 `collector` 地址
- ABI 文件：`web/abi/deposit_abi.txt`

---

## 2. 整体架构

```
用户浏览器 (MetaMask)                     后端 (Go)
     │                                      │
     ├──1. 请求创建充值订单 ─────────────────→│ POST /api/user/crypto/pay
     │←─── 返回 {trade_no, refId,            │   创建 TopUp + CryptoDeposit 记录
     │      contract, token, amount}         │
     │                                       │
     ├──2. 前端调 MetaMask                   │
     │   a) approve(contract, amount)        │
     │   b) depositUSDT/USDC(amount, refId)  │
     │                                       │
     ├──3. 提交 txHash ─────────────────────→│ POST /api/user/crypto/confirm
     │←─── {status: "processing"}            │   保存 txHash，启动异步验证
     │                                       │
     │                                       ├──4. 后端异步验证链上交易
     │                                       │   eth_getTransactionReceipt
     │                                       │   解析 USDTDeposited/USDCDeposited 事件
     │                                       │   验证 refId、amount、user 匹配
     │                                       │
     │                                       ├──5. 确认到账 → 更新状态
     │                                       │   TopUp.Status = "success"
     │                                       │   IncreaseUserQuota(userId, quota)
     │←─── (轮询订单状态) ←──────────────────│
```

---

## 3. 数据库设计

### 3.1 方案：分表（推荐）

**不修改现有 TopUp 表**，新建 `crypto_deposits` 表存储链上特有数据。

#### TopUp 表（不改动）

复用现有字段，链上充值订单的通用部分：

```go
// model/topup.go — 已有结构，不改动
type TopUp struct {
    Id              int     `json:"id"`
    UserId          int     `json:"user_id" gorm:"index"`
    Amount          int64   `json:"amount"`                              // 充值金额 (USD)
    Money           float64 `json:"money"`                               // 实际支付金额
    TradeNo         string  `json:"trade_no" gorm:"unique;type:varchar(255);index"`
    PaymentMethod   string  `json:"payment_method" gorm:"type:varchar(50)"`   // "crypto_usdt" / "crypto_usdc"
    PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50)"` // "bsc"
    CreateTime      int64   `json:"create_time"`
    CompleteTime    int64   `json:"complete_time"`
    Status          string  `json:"status"`                              // pending / success / failed
}
```

新增常量（`model/topup.go`）：

```go
const (
    PaymentMethodCryptoUSDT = "crypto_usdt"
    PaymentMethodCryptoUSDC = "crypto_usdc"
    PaymentProviderBSC      = "bsc"
)
```

#### CryptoDeposit 表（新建）

```go
// model/crypto_deposit.go — 新文件
type CryptoDeposit struct {
    Id              int    `json:"id" gorm:"primaryKey"`
    TopUpTradeNo    string `json:"topup_trade_no" gorm:"type:varchar(255);uniqueIndex"` // 关联 TopUp.TradeNo
    UserId          int    `json:"user_id" gorm:"index"`
    TxHash          string `json:"tx_hash" gorm:"type:varchar(100);index"`
    WalletAddress   string `json:"wallet_address" gorm:"type:varchar(50)"`              // 用户钱包地址
    TokenType       string `json:"token_type" gorm:"type:varchar(10)"`                  // "USDT" / "USDC"
    TokenAddress    string `json:"token_address" gorm:"type:varchar(50)"`               // token 合约地址
    ContractAddress string `json:"contract_address" gorm:"type:varchar(50)"`            // deposit 合约地址
    ChainId         int    `json:"chain_id"`                                            // 56 = BSC 主网
    AmountWei       string `json:"amount_wei" gorm:"type:varchar(80)"`                  // 链上金额 (wei 字符串)
    RefId           uint64 `json:"ref_id"`                                              // 传给合约的 refId
    Confirmations   int    `json:"confirmations"`                                       // 已确认区块数
    Confirmed       bool   `json:"confirmed"`                                           // 链上验证是否完成
    VerifyError     string `json:"verify_error" gorm:"type:varchar(500)"`               // 验证失败原因
    CreateTime      int64  `json:"create_time"`
    ConfirmTime     int64  `json:"confirm_time"`                                        // 链上确认完成时间
}
```

#### 为什么分表

| 对比项 | 加字段到 TopUp | 分表 CryptoDeposit |
|--------|---------------|-------------------|
| 现有代码影响 | 低风险但有侵入 | **零影响** |
| 数据整洁度 | 大量 null 字段 | **每行都有意义** |
| 扩展性 | 加新链要继续加字段 | **加行即可** |
| 查询账单历史 | 直接查 | TopUp 主查 + 按需 JOIN |
| 管理员补单 | 复用 | **复用**（只操作 TopUp） |

#### 注册迁移

在 `model/main.go` 的 `migrateDBFast()` 的 migrations 列表中新增：

```go
{&CryptoDeposit{}, "CryptoDeposit"},
```

---

## 4. 后端设计

### 4.1 新增配置项（.env）

```env
# 链上充值开关
CRYPTO_TOPUP_ENABLED=true
# BSC 公共 RPC
BSC_RPC_URL=https://rpc.nodeflare.app/bnb/public
# 合约地址
DEPOSIT_CONTRACT_ADDRESS=0x2aDcc3f28fcDfaF991e47443e71e7D1B491E64f8
# Token 地址
USDT_TOKEN_ADDRESS=0x55d398326f99059fF775485246999027B3197955
USDC_TOKEN_ADDRESS=0x8AC76a51cc950d9822D68b83fE1Ad97B32Cd580d
# 最小充值金额 (USD)
CRYPTO_MIN_TOPUP=10
# 链上确认区块数
CRYPTO_CONFIRMATIONS=15
```
后端 refid怎么生成?
### 4.2 新增文件

| 文件 | 说明 |
|------|------|
| `model/crypto_deposit.go` | CryptoDeposit 模型 + CRUD 方法 + RechargeCrypto 入账逻辑 |
| `controller/topup_crypto.go` | 创建订单 / 提交 txHash / 查询状态 |
| `service/crypto_verify.go` | 链上交易验证（RPC 调用 + event 解析） |
| `setting/crypto.go` | 加载链上充值环境变量 |

### 4.3 API 路由

```go
// router/api-router.go — selfRoute 下新增
selfRoute.POST("/crypto/pay",     middleware.CriticalRateLimit(), controller.RequestCryptoPay)
selfRoute.POST("/crypto/confirm", middleware.CriticalRateLimit(), controller.ConfirmCryptoTx)
selfRoute.GET("/crypto/status",   controller.GetCryptoTxStatus)
```

### 4.4 核心流程

#### `POST /api/user/crypto/pay` — 创建充值订单

```
请求: { amount: 100, token: "USDT" }
响应: {
  trade_no: "CRYPTO-1-1720000000-abc123",
  ref_id: 42,                                    // CryptoDeposit.Id → 合约 refId
  contract: "0x2aDcc3f28fcDfaF991e47443e71e7D1B491E64f8",
  token_address: "0x55d398326f99059fF775485246999027B3197955",
  amount_wei: "100000000000000000000",            // 100 * 10^18
  chain_id: 56
}
```

实现步骤：

1. 校验 `token` 为 "USDT" 或 "USDC"
2. 校验 `amount` >= `CRYPTO_MIN_TOPUP`
3. 创建 TopUp 记录：

   ```go
   topUp := &model.TopUp{
       UserId:          userId,
       Amount:          amount,       // USD 整数
       Money:           float64(amount), // crypto 1:1
       TradeNo:         fmt.Sprintf("CRYPTO-%d-%d-%s", userId, time.Now().Unix(), randstr.String(6)),
       PaymentMethod:   model.PaymentMethodCryptoUSDT, // 或 USDC
       PaymentProvider: model.PaymentProviderBSC,
       CreateTime:      time.Now().Unix(),
       Status:          common.TopUpStatusPending,
   }
   ```

4. 创建 CryptoDeposit 记录（TopUpTradeNo 关联）
5. 将 `CryptoDeposit.Id` 作为 `refId` 返回给前端

#### `POST /api/user/crypto/confirm` — 提交交易哈希

```
请求: { trade_no: "CRYPTO-1-...", tx_hash: "0xabc...", wallet_address: "0x123..." }
响应: { status: "processing" }
```

1. 校验 trade_no 归属当前用户、状态为 pending
2. 校验 tx_hash 格式（0x + 64 hex）
3. 更新 CryptoDeposit.TxHash 和 WalletAddress
4. 启动异步 goroutine → `service.VerifyCryptoDeposit(tradeNo)`

#### `GET /api/user/crypto/status?trade_no=xxx` — 查询状态

```
响应: {
  status: "processing" | "success" | "failed",
  tx_hash: "0x...",
  confirmations: 8,
  required_confirmations: 15,
  error: ""
}
```

前端轮询此接口（每 5 秒一次）直到 status 为终态。

#### 链上验证逻辑（`service/crypto_verify.go`）

```go
func VerifyCryptoDeposit(tradeNo string) {
    // 1. 查询 CryptoDeposit 和 TopUp
    // 2. 用 ethclient 连接 BSC RPC
    // 3. 轮询 eth_getTransactionReceipt(txHash)，最多重试 30 次，间隔 10 秒
    // 4. 检查 receipt.Status == 1（交易成功）
    // 5. 解析 receipt.Logs 中的 USDTDeposited / USDCDeposited 事件：
    //    - topic[0] 匹配事件签名
    //    - 解码 (id, refId, amount)
    // 6. 验证：
    //    - event.refId == cryptoDeposit.RefId
    //    - event.amount == 预期 amountWei
    //    - receipt.To == deposit 合约地址
    // 7. 等待区块确认数 >= CRYPTO_CONFIRMATIONS
    // 8. 全部通过 → 事务内：
    //    a. CryptoDeposit.Confirmed = true
    //    b. TopUp.Status = "success"
    //    c. model.IncreaseUserQuota(userId, quotaToAdd)
    //    d. RecordTopupLog(...)
    // 9. 验证失败 → TopUp.Status = "failed"，记录错误原因
}
```

Event 签名（用于 topic 匹配）：

```
USDTDeposited(address indexed user, uint256 id, uint256 refId, uint256 amount)
→ keccak256 = 与 deposit_abi.txt 中定义一致

USDCDeposited(address indexed user, uint256 id, uint256 refId, uint256 amount)
→ 同结构
```

### 4.5 入账函数（`model/crypto_deposit.go`）

复用现有模式，参考 `RechargeWaffo`：

```go
func RechargeCrypto(tradeNo string, callerIp string) error {
    // 事务内：
    // 1. SELECT FOR UPDATE topup WHERE trade_no = ?
    // 2. 校验 payment_provider == "bsc"
    // 3. 幂等：已 success 直接返回
    // 4. quotaToAdd = amount * QuotaPerUnit
    // 5. topUp.Status = "success", topUp.CompleteTime = now
    // 6. UPDATE user SET quota = quota + quotaToAdd
    // 7. 更新 CryptoDeposit.Confirmed = true
    // 事务外：RecordTopupLog(...)
}
```

### 4.6 Go 依赖

```
go get github.com/ethereum/go-ethereum
```

仅使用 `ethclient`（RPC 连接）+ `abi`（event 解析）+ `common`（hex/big.Int），不生成合约 binding。

---

## 5. 前端设计

### 5.1 新增文件

| 文件 | 说明 |
|------|------|
| `features/wallet/hooks/use-crypto-payment.ts` | 链上充值 hook（MetaMask 交互 + 状态轮询） |
| `features/wallet/components/crypto-payment-dialog.tsx` | 链上充值分步弹窗 |

### 5.2 修改文件

| 文件 | 修改内容 |
|------|----------|
| `features/wallet/api.ts` | 新增 `requestCryptoPay`、`confirmCryptoTx`、`getCryptoTxStatus` |
| `features/wallet/types.ts` | 新增 `CryptoPaymentRequest/Response`、`CryptoTxStatus` 类型 |
| `features/wallet/components/recharge-form-card.tsx` | 充值区域添加 USDT/USDC 按钮 |
| `features/wallet/index.tsx` | 集成 `useCryptoPayment` hook |
| `controller/topup.go`（后端） | `GetTopUpInfo` 返回 `enable_crypto_topup` 字段 |

### 5.3 前端充值流程

```
1. 用户输入金额，选择 "USDT (BSC)" 或 "USDC (BSC)"
2. 点击充值 → 调后端 POST /api/user/crypto/pay 创建订单
3. 弹出 CryptoPaymentDialog，分步引导：
   ┌─────────────────────────────────────────────┐
   │ Step 1: 连接钱包                              │
   │   检测 window.ethereum (MetaMask)            │
   │   切换到 BSC 网络 (chainId: 0x38)            │
   │                                              │
   │ Step 2: 授权 (Approve)                        │
   │   调用 token.approve(depositContract, amount) │
   │   等待交易确认                                 │
   │                                              │
   │ Step 3: 充值 (Deposit)                        │
   │   调用 contract.depositUSDT(amount, refId)    │
   │   等待交易确认                                 │
   │                                              │
   │ Step 4: 等待后端确认                           │
   │   提交 txHash → POST /crypto/confirm          │
   │   轮询 GET /crypto/status 直到终态             │
   │   显示确认进度 (8/15 confirmations)            │
   └─────────────────────────────────────────────┘
4. 充值成功 → 刷新余额，显示 BscScan 交易链接
```

### 5.4 前端依赖

```
bun add ethers
```

使用 `ethers.BrowserProvider` 连接 MetaMask，`ethers.Contract` 构造合约调用。

### 5.5 合约 ABI

前端使用 `web/abi/deposit_abi.txt` 中的 ABI，仅需 `depositUSDT`、`depositUSDC` 两个方法。

ERC20 approve ABI 内联即可：

```ts
const ERC20_ABI = ["function approve(address spender, uint256 amount) returns (bool)"]
```

---

## 6. 安全考虑

| 风险 | 防护措施 |
|------|----------|
| 伪造 txHash | 后端独立读取链上 receipt，不信任前端的金额/状态数据 |
| 重放攻击 | refId (CryptoDeposit.Id) 与订单一一对应，已完成不重复入账 |
| 金额篡改 | 后端对比链上 event.amount 与订单预期 amountWei |
| RPC 不可用 | 重试机制（30 次 × 10 秒）+ 管理员手动补单（复用 AdminCompleteTopUp） |
| 合约地址注入 | 合约/token 地址由后端配置返回，前端不硬编码 |
| 并发重复入账 | LockOrder(tradeNo) + 数据库事务 FOR UPDATE（复用现有模式） |

---

## 7. 用户体验

- 钱包充值区域新增 "USDT (BSC)" 和 "USDC (BSC)" 两个支付方式按钮
- 点击后弹出分步弹窗，每步显示实时状态（等待签名 / 交易中 / 确认中 8/15）
- 支持查看链上交易（链接到 `https://bscscan.com/tx/{txHash}`）
- 充值记录（账单历史）中显示 tx_hash，可点击跳转 BscScan
- 无需注册额外账号，连接 MetaMask 即可充值

---

## 8. 实现顺序

1. **后端配置**：`setting/crypto.go` 加载环境变量
2. **数据库**：`model/crypto_deposit.go` 新建 CryptoDeposit 表 + 注册迁移
3. **后端 API**：`controller/topup_crypto.go` 三个接口 + `GetTopUpInfo` 扩展
4. **链上验证**：`service/crypto_verify.go` 异步 RPC 验证 + 入账
5. **前端 API 层**：`api.ts` + `types.ts` 新增接口和类型
6. **前端 UI**：充值按钮 + `crypto-payment-dialog.tsx` + `use-crypto-payment.ts`
7. **联调测试**：BSC 测试网验证完整流程
8. **上线**：切换到主网 RPC + 合约地址
