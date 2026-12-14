package api

import (
	"net/http"
	"strconv"
	"strings"

	"gopay/src/config"
	"gopay/src/middleware"
	"gopay/src/model"
	"gopay/src/service"

	"github.com/gin-gonic/gin"
)

// 收银台安全接口：前端只持有短期收银凭证 ct（cashier token），不接触任何可篡改的金额/商户/回调。
// 服务端按 ct 还原订单，金额、商品、回调全部以数据库为准。

// cashierOrderFromToken 从 ct 还原订单；同时校验归属商户仍然有效。
func (h *PayHandler) cashierOrderFromToken(ct string) (*model.Order, error) {
	tradeNo, err := service.ParseCashierToken(ct)
	if err != nil {
		return nil, err
	}
	order, err := h.orderSvc.GetOrderByTradeNoAny(tradeNo)
	if err != nil {
		return nil, err
	}
	return order, nil
}

// methodCodesForChannel 由通道 paymethod 推导收银台可提供的支付方式集合。
func methodCodesForChannel(ch *model.Channel) []string {
	set := map[string]bool{}
	if strings.TrimSpace(ch.Paymethod) == "" {
		return []string{"native", "jsapi", "mweb"}
	}
	for _, code := range strings.Split(ch.Paymethod, ",") {
		switch strings.TrimSpace(code) {
		case "1":
			set["native"] = true
		case "2", "4":
			set["jsapi"] = true
		case "3":
			set["mweb"] = true
		}
	}
	if len(set) == 0 {
		return []string{"native"}
	}
	out := make([]string, 0, len(set))
	for _, m := range []string{"jsapi", "mweb", "native"} {
		if set[m] {
			out = append(out, m)
		}
	}
	return out
}

// inferEnv 根据 UA 判断访问环境：wechat(微信内) / mobile(手机外部) / pc。
func inferEnv(ua string) string {
	u := strings.ToLower(ua)
	if strings.Contains(u, "micromessenger") {
		return "wechat"
	}
	return inferDeviceByUA(ua)
}

// CashierInfo GET /api/pay/cashier/info?ct=
func (h *PayHandler) CashierInfo(c *gin.Context) {
	order, err := h.cashierOrderFromToken(c.Query("ct"))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "收银凭证无效或已过期，请返回重新发起支付"})
		return
	}
	var user model.User
	config.DB.First(&user, order.UID)
	channel, _ := h.paymentSvc.GetChannelConfig(order.Channel)
	methods := []string{"native", "jsapi", "mweb"}
	if channel != nil {
		methods = methodCodesForChannel(channel)
	}
	isEpay := strings.Contains(order.Ext, `"epay"`)
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"trade_no":     order.TradeNo,
			"out_trade_no": order.OutTradeNo,
			"name":         order.Name,
			"money":        order.Money,
			"money_text":   strconv.FormatFloat(order.Money, 'f', 2, 64),
			"status":       order.Status,
			"merchant":     user.Username,
			"methods":      methods,
			"source":       boolToSource(isEpay),
			"is_epay":      isEpay,
			"return_url":   order.ReturnURL,
			"wx_oauth_on":  service.NewWxOAuth().Enabled(),
			"env":          inferEnv(c.GetHeader("User-Agent")),
		},
	})
}

func boolToSource(isEpay bool) string {
	if isEpay {
		return "epay"
	}
	return "cashier"
}

// CashierPay POST /api/pay/cashier/pay  body: ct, method(native|jsapi|mweb), code(可选)
func (h *PayHandler) CashierPay(c *gin.Context) {
	ct := strings.TrimSpace(payStringParam(c, "ct"))
	method := strings.ToLower(strings.TrimSpace(payStringParam(c, "method")))
	code := strings.TrimSpace(payStringParam(c, "code"))

	order, err := h.cashierOrderFromToken(ct)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "收银凭证无效或已过期，请返回重新发起支付"})
		return
	}
	if order.Status == model.OrderStatusPaid || order.Status == model.OrderStatusRefunded {
		c.JSON(http.StatusOK, gin.H{"code": 0, "paid": true, "msg": "订单已支付"})
		return
	}
	if order.Status != model.OrderStatusPending {
		c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "订单状态不允许支付"})
		return
	}

	// 切换支付方式前先查一次原订单状态，避免重复扣款。
	if _, rerr := service.RefreshOrderStatus(order.TradeNo); rerr == nil {
		if latest, _ := h.orderSvc.GetOrder(order.TradeNo); latest != nil && latest.Status == model.OrderStatusPaid {
			c.JSON(http.StatusOK, gin.H{"code": 0, "paid": true, "msg": "订单已支付"})
			return
		}
	}

	device := inferDeviceByUA(c.GetHeader("User-Agent"))
	base := resolveRequestBaseURL(c)

	switch method {
	case "", "native":
		res, err := h.paymentSvc.PayOrder(order.TradeNo, "scan", "", "pc", base, middleware.GetRealIP(c))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 1, "msg": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "result": res})
		return
	case "mweb":
		res, err := h.paymentSvc.PayOrder(order.TradeNo, "wap", "", "mobile", base, middleware.GetRealIP(c))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 1, "msg": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "result": res})
		return
	case "jsapi":
		wx := service.NewWxOAuth()
		openid := ""
		if code != "" {
			oid, err := wx.ExchangeOpenID(code)
			if err != nil {
				c.JSON(http.StatusOK, gin.H{"code": 1, "msg": err.Error()})
				return
			}
			openid = oid
		}
		if openid == "" {
			if !wx.Enabled() {
				c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "该商户未配置收银台公众号授权，无法使用微信内支付，请改用扫码支付"})
				return
			}
			// 回跳地址带回 ct，微信会附加 code 与 state 到该地址。
			redirectURI := strings.TrimRight(base, "/") + "/cashier/pay?ct=" + ct
			authURL, aerr := wx.AuthorizeURL(redirectURI, ct)
			if aerr != nil {
				c.JSON(http.StatusOK, gin.H{"code": 1, "msg": aerr.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"code": 0, "need_oauth": true, "auth_url": authURL})
			return
		}
		res, err := h.paymentSvc.PayOrder(order.TradeNo, "jsapi", openid, device, base, middleware.GetRealIP(c))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 1, "msg": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "result": res})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "不支持的支付方式"})
}

// CashierStatus GET /api/pay/cashier/status?ct=  供前端轮询
func (h *PayHandler) CashierStatus(c *gin.Context) {
	order, err := h.cashierOrderFromToken(c.Query("ct"))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": 1, "msg": "收银凭证无效或已过期"})
		return
	}
	// 主动查一次，尽量推进状态
	_, _ = service.RefreshOrderStatus(order.TradeNo)
	order, _ = h.orderSvc.GetOrderByTradeNoAny(order.TradeNo)
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{
		"trade_no":   order.TradeNo,
		"status":     order.Status,
		"money":      order.Money,
		"return_url": order.ReturnURL,
	}})
}
