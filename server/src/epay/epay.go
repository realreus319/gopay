// Package epay 实现彩虹易支付 V1 协议中与收银无关的纯函数：签名、金额换算、扁平化 JSON。
// 协议：待签名串为「非空参数按键升序拼 k=v&k=v」（不含 sign、sign_type），末尾直接拼接商户密钥，取 MD5 小写十六进制。
// 该规则与 video-canvas 的 epay 适配器严格对齐，保证已有易支付应用可零改动接入。
package epay

import (
	"bytes"
	"crypto/md5" //nolint:gosec // 易支付协议规定使用 MD5 签名
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Canonical 把参数按键的字节序升序拼成 k=v&k=v，跳过空值和 exclude 中的键。
func Canonical(values map[string]string, exclude ...string) string {
	skip := make(map[string]bool, len(exclude))
	for _, k := range exclude {
		skip[k] = true
	}
	keys := make([]string, 0, len(values))
	for k, v := range values {
		if v != "" && !skip[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + values[k]
	}
	return strings.Join(parts, "&")
}

// Sign 计算易支付 MD5 签名：md5(Canonical(不含 sign/sign_type) + key)，小写十六进制。
func Sign(values map[string]string, key string) string {
	sum := md5.Sum([]byte(Canonical(values, "sign", "sign_type") + key)) //nolint:gosec // 协议规定
	return hex.EncodeToString(sum[:])
}

// VerifySign 校验易支付签名（常量时间比较，空签名永远失败）。
func VerifySign(values map[string]string, key string) bool {
	actual := strings.ToLower(strings.TrimSpace(values["sign"]))
	expected := Sign(values, key)
	return actual != "" && len(actual) == len(expected) &&
		subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

// YuanFromFen 把分换算成两位小数的「元」字符串：10000 → "100.00"。
func YuanFromFen(fen int) string {
	if fen < 0 {
		fen = 0
	}
	return fmt.Sprintf("%d.%02d", fen/100, fen%100)
}

// YuanString 把浮点元金额规整成两位小数字符串，避免 "10" "10.5" 之类不稳定输出。
func YuanString(yuan float64) string {
	return fmt.Sprintf("%.2f", yuan)
}

// FenFromYuan 把「元」字符串精确换算成分，只接受非负十进制、最多两位小数；不四舍五入。
func FenFromYuan(s string) (int, error) {
	s = strings.TrimSpace(s)
	whole, frac, hasDot := strings.Cut(s, ".")
	if whole == "" || !allDigits(whole) || (hasDot && (frac == "" || len(frac) > 2 || !allDigits(frac))) {
		return 0, fmt.Errorf("金额格式无效：%q", s)
	}
	y, err := strconv.Atoi(whole)
	if err != nil {
		return 0, fmt.Errorf("金额格式无效：%q", s)
	}
	cents := 0
	if hasDot {
		cents, _ = strconv.Atoi((frac + "0")[:2])
	}
	if y > (1<<31-1)/100 {
		return 0, fmt.Errorf("金额过大：%q", s)
	}
	return y*100 + cents, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// JSONStrings 把 JSON 对象的顶层标量拍平成 键→字符串，数字保留原文（1.50 不会变 1.5）。
func JSONStrings(body []byte) (map[string]string, error) {
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(body)))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("不是合法的 JSON 对象：%w", err)
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		out[k] = scalarString(v)
	}
	return out, nil
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	default:
		return ""
	}
}
