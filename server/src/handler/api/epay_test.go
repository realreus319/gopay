package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"gopay/src/config"
	"gopay/src/epay"
	"gopay/src/model"

	"github.com/gin-gonic/gin"
)

func setupEpayTest(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	config.LoadConfig(dbPath, "18099")
	config.InitDB()
	// 商户 + 支付类型 + 通道
	key := "testmerchantkey0000000000000000ab"
	config.DB.Create(&model.User{UID: 10001, GID: 10000, Key: key, Username: "测试商户", Pay: 1, Status: 1, Settle: 1, Refund: 1})
	config.DB.Create(&model.PayType{ID: 2, Name: "wechatpay", Showname: "微信支付", Status: 1})
	config.DB.Create(&model.Channel{ID: 10101, Type: 2, Plugin: "wxpay", Name: "微信", Status: 1, Paymethod: "1,2,3", Rate: 0.6, Costrate: 0.6})
	r := gin.New()
	h := NewPayHandler()
	r.POST("/submit.php", h.EpaySubmit)
	r.POST("/mapi.php", h.EpayMapi)
	r.GET("/api.php", h.EpayAPI)
	r.GET("/api/pay/cashier/info", h.CashierInfo)
	return r
}

func signEpay(vals map[string]string, key string) {
	vals["sign"] = epay.Sign(vals, key)
	vals["sign_type"] = "MD5"
}

func TestEpayEndToEnd(t *testing.T) {
	r := setupEpayTest(t)
	key := "testmerchantkey0000000000000000ab"

	vals := map[string]string{
		"pid": "10001", "type": "wxpay", "out_trade_no": "E2E-001", "name": "测试商品",
		"money": "1.00", "notify_url": "https://example.com/n", "return_url": "https://example.com/r",
	}
	signEpay(vals, key)
	form := url.Values{}
	for k, v := range vals {
		form.Set(k, v)
	}

	// 1) mapi.php 下单
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mapi.php", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("mapi parse: %v body=%s", err, w.Body.String())
	}
	if resp["code"] != "1" || resp["payurl"] == "" {
		t.Fatalf("mapi should succeed: %s", w.Body.String())
	}
	u, _ := url.Parse(resp["payurl"])
	ct := u.Query().Get("ct")
	if ct == "" {
		t.Fatalf("payurl missing ct: %s", resp["payurl"])
	}

	// 2) 收银台信息
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/pay/cashier/info?ct="+url.QueryEscape(ct), nil))
	var info struct {
		Code int `json:"code"`
		Data struct {
			Merchant string  `json:"merchant"`
			Money    float64 `json:"money"`
			Name     string  `json:"name"`
		} `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &info)
	if info.Code != 0 || info.Data.Merchant != "测试商户" || info.Data.Name != "测试商品" || info.Data.Money != 1 {
		t.Fatalf("cashier info wrong: %s", w.Body.String())
	}

	// 3) 篡改凭证必须失败
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/pay/cashier/info?ct="+url.QueryEscape(ct+"x"), nil))
	var bad struct {
		Code int `json:"code"`
	}
	json.Unmarshal(w.Body.Bytes(), &bad)
	if bad.Code == 0 {
		t.Fatalf("tampered token should fail: %s", w.Body.String())
	}

	// 4) 错误签名下单必须失败
	badVals := map[string]string{"pid": "10001", "type": "wxpay", "out_trade_no": "E2E-002", "name": "x", "money": "1.00"}
	badVals["sign"] = "deadbeef"
	badVals["sign_type"] = "MD5"
	f2 := url.Values{}
	for k, v := range badVals {
		f2.Set(k, v)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/mapi.php", strings.NewReader(f2.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	var badResp map[string]string
	json.Unmarshal(w.Body.Bytes(), &badResp)
	if badResp["code"] == "1" {
		t.Fatalf("bad sign should fail: %s", w.Body.String())
	}

	// 5) submit.php 302 到收银台
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/submit.php", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "/cashier/pay?ct=") {
		t.Fatalf("submit should 302 to cashier: code=%d loc=%s", w.Code, w.Header().Get("Location"))
	}

	// 6) 商户查询
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api.php?act=query&pid=10001&key="+key, nil))
	var q struct{ Code, Active string }
	json.Unmarshal(w.Body.Bytes(), &q)
	if q.Code != "1" || q.Active != "1" {
		t.Fatalf("merchant query wrong: %s", w.Body.String())
	}
}
