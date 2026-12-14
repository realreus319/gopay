package api

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gopay/src/config"
	"gopay/src/epay"
	"gopay/src/middleware"
	"gopay/src/model"
	"gopay/src/service"

	"github.com/gin-gonic/gin"
)

// 彩虹易支付 V1 兼容层。外部业务应用（如 video-canvas 的 epay 适配器）用这套接口直接接入：
//   POST/GET /submit.php              页面支付：校验签名→建单→302 到收银台
//   POST     /mapi.php                接口支付：校验签名→建单→返回 {code:1, payurl}
//   GET      /api.php?act=order       查单
//   GET      /api.php?act=query       商户信息
// 金额/商户/商品/回调全部由服务端签名后建单，前端无法篡改。

// collectParams 合并 query 与 POST body（表单或 JSON），重复键报错，防止验签绕过。
func collectParams(c *gin.Context) (map[string]string, error) {
	out := map[string]string{}
	add := func(k, v string) error {
		if _, dup := out[k]; dup {
			return errors.New("参数重复：" + k)
		}
		out[k] = v
		return nil
	}
	for k, vs := range c.Request.URL.Query() {
		if len(vs) != 1 {
			return nil, errors.New("参数重复：" + k)
		}
		if err := add(k, vs[0]); err != nil {
			return nil, err
		}
	}
	if c.Request.Method == http.MethodPost {
		ct := strings.ToLower(c.GetHeader("Content-Type"))
		if strings.Contains(ct, "application/json") {
			body := make([]byte, 0)
			if c.Request.Body != nil {
				buf := make([]byte, 64*1024)
				n, _ := c.Request.Body.Read(buf)
				body = buf[:n]
			}
			m, err := epay.JSONStrings(body)
			if err != nil {
				return nil, err
			}
			for k, v := range m {
				if v == "" {
					continue
				}
				if err := add(k, v); err != nil {
					return nil, err
				}
			}
			return out, nil
		}
		if err := c.Request.ParseForm(); err != nil {
			return nil, err
		}
		for k, vs := range c.Request.PostForm {
			if len(vs) != 1 {
				return nil, errors.New("参数重复：" + k)
			}
			if err := add(k, vs[0]); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (h *PayHandler) loadEpayMerchant(pidStr string) (*model.User, error) {
	pid, err := strconv.ParseUint(strings.TrimSpace(pidStr), 10, 32)
	if err != nil || pid == 0 {
		return nil, errors.New("商户号无效")
	}
	var user model.User
	if err := config.DB.First(&user, uint(pid)).Error; err != nil {
		return nil, errors.New("商户不存在")
	}
	if user.Status != 1 {
		return nil, errors.New("商户已被禁用")
	}
	if user.Pay != 1 {
		return nil, errors.New("商户没有支付权限")
	}
	return &user, nil
}

// payTypeFromEpay 取易支付 type（wxpay/alipay）对应的系统支付类型 ID。缺省按设备推断。
func (h *PayHandler) payTypeFromEpay(params map[string]string, device string) (int, error) {
	method := strings.ToLower(strings.TrimSpace(params["type"]))
	if method == "" {
		// 没显式指定时，按设备给一个默认，微信优先（本文档场景）。
		method = "wxpay"
	}
	switch method {
	case "wxpay", "wechat", "weixin":
		return h.orderSvc.PayTypeByMethod("wechat")
	case "alipay", "ali":
		return h.orderSvc.PayTypeByMethod("alipay")
	}
	return 0, errors.New("不支持的支付方式：" + method)
}

// buildEpayOrder 完成易支付建单（校验→建单→签发收银凭证），返回收银台地址。
func (h *PayHandler) buildEpayOrder(c *gin.Context, params map[string]string) (string, *model.Order, error) {
	user, err := h.loadEpayMerchant(params["pid"])
	if err != nil {
		return "", nil, err
	}
	if !epay.VerifySign(params, user.Key) {
		log.Printf("[epay_sign_failed] pid=%s, out_trade_no=%s", params["pid"], params["out_trade_no"])
		return "", nil, errors.New("签名错误")
	}
	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	name := strings.TrimSpace(params["name"])
	moneyStr := strings.TrimSpace(params["money"])
	if outTradeNo == "" || name == "" || moneyStr == "" {
		return "", nil, errors.New("参数错误")
	}
	moneyFen, err := epay.FenFromYuan(moneyStr)
	if err != nil || moneyFen <= 0 {
		return "", nil, errors.New("金额格式错误")
	}
	money := float64(moneyFen) / 100

	device := strings.TrimSpace(params["device"])
	if device == "" {
		device = inferDeviceByUA(c.GetHeader("User-Agent"))
	}
	typeID, err := h.payTypeFromEpay(params, device)
	if err != nil {
		return "", nil, err
	}

	ip := middleware.GetRealIP(c)
	base := resolveRequestBaseURL(c)

	submitParams := service.SubmitParams{
		UID:        user.UID,
		OutTradeNo: outTradeNo,
		Type:       typeID,
		Name:       name,
		Money:      money,
		NotifyURL:  strings.TrimSpace(params["notify_url"]),
		ReturnURL:  strings.TrimSpace(params["return_url"]),
		Param:      strings.TrimSpace(params["param"]),
		IP:         ip,
		Device:     device,
		BaseURL:    base,
	}
	order, _, err := h.paymentSvc.BuildPendingOrder(submitParams)
	if err != nil {
		return "", nil, err
	}
	// 标记来源为易支付，支付成功后按易支付协议回调商户。
	if err := config.DB.Model(order).Update("ext", `{"source":"epay"}`).Error; err != nil {
		log.Printf("[epay_mark_ext_failed] trade_no=%s, error=%s", order.TradeNo, err.Error())
	}
	order.Ext = `{"source":"epay"}`

	token, err := service.IssueCashierToken(order.TradeNo, 30*time.Minute)
	if err != nil {
		return "", nil, err
	}
	cashierURL := strings.TrimRight(base, "/") + "/cashier/pay?ct=" + url.QueryEscape(token)
	return cashierURL, order, nil
}

// EpaySubmit 处理 POST/GET /submit.php：建单后 302 到收银台。
func (h *PayHandler) EpaySubmit(c *gin.Context) {
	params, err := collectParams(c)
	if err != nil {
		c.String(http.StatusOK, "fail: "+err.Error())
		return
	}
	payURL, order, err := h.buildEpayOrder(c, params)
	if err != nil {
		log.Printf("[epay_submit_failed] pid=%s, out_trade_no=%s, reason=%s", params["pid"], params["out_trade_no"], err.Error())
		renderError(c, err.Error())
		return
	}
	log.Printf("[epay_submit_ok] pid=%s, trade_no=%s, out_trade_no=%s", params["pid"], order.TradeNo, order.OutTradeNo)
	c.Redirect(http.StatusFound, payURL)
}

// EpayMapi 处理 POST /mapi.php：建单后返回 JSON。
func (h *PayHandler) EpayMapi(c *gin.Context) {
	params, err := collectParams(c)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": err.Error()})
		return
	}
	payURL, order, err := h.buildEpayOrder(c, params)
	if err != nil {
		log.Printf("[epay_mapi_failed] pid=%s, out_trade_no=%s, reason=%s", params["pid"], params["out_trade_no"], err.Error())
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": err.Error()})
		return
	}
	log.Printf("[epay_mapi_ok] pid=%s, trade_no=%s, out_trade_no=%s", params["pid"], order.TradeNo, order.OutTradeNo)
	c.JSON(http.StatusOK, gin.H{
		"code":         "1",
		"trade_no":     order.TradeNo,
		"out_trade_no": order.OutTradeNo,
		"payurl":       payURL,
		"money":        epay.YuanString(order.Money),
	})
}

// EpayAPI 处理 GET/POST /api.php?act=order|query。
func (h *PayHandler) EpayAPI(c *gin.Context) {
	params, err := collectParams(c)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": err.Error()})
		return
	}
	act := strings.ToLower(strings.TrimSpace(params["act"]))
	switch act {
	case "order":
		h.epayQueryOrder(c, params)
	case "query":
		h.epayMerchantQuery(c, params)
	default:
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": "未知操作"})
	}
}

func (h *PayHandler) epayQueryOrder(c *gin.Context, params map[string]string) {
	user, err := h.loadEpayMerchant(params["pid"])
	if err != nil || !strings.EqualFold(strings.TrimSpace(params["key"]), user.Key) {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": "商户校验失败"})
		return
	}
	outTradeNo := strings.TrimSpace(params["out_trade_no"])
	if outTradeNo == "" {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": "缺少订单号"})
		return
	}
	order, err := h.orderSvc.GetOrderByOutTradeNo(outTradeNo, user.UID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": "订单不存在"})
		return
	}
	status := "0"
	if order.Status == model.OrderStatusPaid || order.Status == model.OrderStatusRefunded {
		status = "1"
	}
	endtime := ""
	if !order.Endtime.IsZero() {
		endtime = order.Endtime.In(cnLocation()).Format("2006-01-02 15:04:05")
	}
	c.JSON(http.StatusOK, gin.H{
		"code":         "1",
		"pid":          strconv.FormatUint(uint64(user.UID), 10),
		"trade_no":     order.TradeNo,
		"out_trade_no": order.OutTradeNo,
		"type":         "wxpay",
		"name":         order.Name,
		"money":        epay.YuanString(order.Money),
		"status":       status,
		"endtime":      endtime,
	})
}

func (h *PayHandler) epayMerchantQuery(c *gin.Context, params map[string]string) {
	user, err := h.loadEpayMerchant(params["pid"])
	if err != nil || !strings.EqualFold(strings.TrimSpace(params["key"]), user.Key) {
		c.JSON(http.StatusOK, gin.H{"code": "-1", "msg": "商户校验失败"})
		return
	}
	active := "1"
	if user.Status != 1 {
		active = "0"
	}
	c.JSON(http.StatusOK, gin.H{
		"code":     "1",
		"pid":      strconv.FormatUint(uint64(user.UID), 10),
		"username": user.Username,
		"active":   active,
		"money":    epay.YuanString(user.Money),
	})
}

// renderError 输出一个简洁的错误页（submit.php 场景浏览器直接打开）。
func renderError(c *gin.Context, msg string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>支付失败</title>
<style>body{font-family:-apple-system,BlinkMacSystemFont,"PingFang SC",sans-serif;background:#f5f6f8;color:#333;margin:0}
.wrap{max-width:420px;margin:18vh auto;background:#fff;border-radius:14px;padding:28px;box-shadow:0 8px 30px rgba(0,0,0,.06);text-align:center}
.t{font-size:18px;font-weight:600;margin:12px 0}.m{color:#888;font-size:14px}</style></head>
<body><div class="wrap"><div style="font-size:40px">⚠️</div><div class="t">支付发起失败</div><div class="m">`+htmlEscape(msg)+`</div></div></body></html>`)
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}

// cnLocation 东八区时区，用于输出易支付时间字段。
func cnLocation() *time.Location { return time.FixedZone("CST", 8*3600) }
