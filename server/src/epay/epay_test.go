package epay

import "testing"

func TestSignMatchesEpayV1(t *testing.T) {
	vals := map[string]string{
		"pid": "10001", "type": "wxpay", "out_trade_no": "T1", "name": "测试",
		"money": "1.00", "notify_url": "https://x/n", "return_url": "https://x/r",
	}
	// 预计算值：md5("money=1.00&name=测试&notify_url=https://x/n&out_trade_no=T1&pid=10001&return_url=https://x/r&type=wxpay"+"abc")
	if got := Sign(vals, "abc"); got != "7fb225dec572e94ebcb43843e8851a89" {
		t.Fatalf("sign mismatch: %s", got)
	}
	vals["sign"] = "7fb225dec572e94ebcb43843e8851a89"
	vals["sign_type"] = "MD5"
	if !VerifySign(vals, "abc") {
		t.Fatal("verify should pass")
	}
	vals["money"] = "9.99"
	if VerifySign(vals, "abc") {
		t.Fatal("tampered money must fail verify")
	}
	if VerifySign(map[string]string{}, "abc") {
		t.Fatal("empty sign must fail")
	}
}

func TestFenYuanRoundTrip(t *testing.T) {
	cases := map[string]int{"1": 100, "1.00": 100, "0.01": 1, "10.5": 1050, "100.00": 10000}
	for in, want := range cases {
		got, err := FenFromYuan(in)
		if err != nil || got != want {
			t.Fatalf("FenFromYuan(%q)=%d,%v want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-1", "1.234", "1.", "1,000", "1e3", "abc"} {
		if _, err := FenFromYuan(bad); err == nil {
			t.Fatalf("FenFromYuan(%q) should fail", bad)
		}
	}
	if YuanFromFen(10000) != "100.00" || YuanFromFen(1) != "0.01" {
		t.Fatal("YuanFromFen wrong")
	}
}
