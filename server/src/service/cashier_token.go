package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"gopay/src/config"
)

// 收银凭证（cashier token）用于把「服务端已创建的订单」安全地交给前端收银台。
// 前端只持有一个不透明 token，金额、商户、商品、回调都由服务端按订单号还原，
// 从而杜绝“开放收银台下单接口被前端篡改金额/商户/回调”的风险。
//
// token 结构：base64url(payload).base64url(hmacSHA256(payload))，payload 为 JSON。
// 签名密钥取自系统密钥 sys_key 派生，不能伪造；exp 控制有效期，过期后需重新下单。

type cashierTokenPayload struct {
	TradeNo string `json:"t"` // 平台订单号
	Exp     int64  `json:"e"` // 过期时间（unix 秒）
}

// ErrCashierToken 表示收银凭证无效/过期/被篡改。
var ErrCashierToken = errors.New("收银凭证无效或已过期")

func cashierTokenKey() []byte {
	base := strings.TrimSpace(config.AppConfig.SysKey)
	if base == "" {
		base = "paygosyskey2024"
	}
	mac := hmac.New(sha256.New, []byte(base))
	mac.Write([]byte("|cashier_token|v1"))
	return mac.Sum(nil)
}

// IssueCashierToken 为一笔订单签发短期收银凭证。ttl 建议 30 分钟，覆盖用户扫码/切换支付方式的耗时。
func IssueCashierToken(tradeNo string, ttl time.Duration) (string, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return "", errors.New("订单号为空")
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	payload, err := json.Marshal(cashierTokenPayload{TradeNo: tradeNo, Exp: time.Now().Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, cashierTokenKey())
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig, nil
}

// ParseCashierToken 校验签名与有效期，返回订单号。
func ParseCashierToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	body, sig, ok := strings.Cut(token, ".")
	if !ok || body == "" || sig == "" {
		return "", ErrCashierToken
	}
	mac := hmac.New(sha256.New, cashierTokenKey())
	mac.Write([]byte(body))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return "", ErrCashierToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", ErrCashierToken
	}
	var p cashierTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", ErrCashierToken
	}
	if strings.TrimSpace(p.TradeNo) == "" {
		return "", ErrCashierToken
	}
	if p.Exp > 0 && time.Now().Unix() > p.Exp {
		return "", ErrCashierToken
	}
	return p.TradeNo, nil
}

// CashierNonce 生成用于收银台展示的短随机串（订单备注、幂等键等）。
func CashierNonce() string {
	now := time.Now().UnixNano()
	mac := hmac.New(sha256.New, cashierTokenKey())
	mac.Write([]byte(strconv.FormatInt(now, 10)))
	sum := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum[:9])
}
