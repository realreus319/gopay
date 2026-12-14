# GoPay 外部业务接入文档

GoPay 是一个可被多个外部业务应用复用的统一支付网关。对外提供两套接入方式：

1. **彩虹易支付 V1 兼容协议**（推荐已有易支付适配器的应用直接接入，零改动）；
2. **GoPay 原生 JSON 接口**（自定义收银台体验、需要更完整控制时使用）。

支付方式自动识别（微信内 JSAPI / 手机外部 H5 / PC 扫码）由 GoPay 收银台完成，外部应用无需关心微信支付细节。

正式地址：`https://pay.example.com`

---

## 一、签约与商户配置

每个业务应用在 GoPay 后台注册为一个独立商户，获得：

- `pid`：商户号（例如 `10000`）
- `key`（又称商户密钥 / 商户 API Key）：用于签名，**只在服务端保存，绝不放入前端**

商户可分别配置：微信/支付宝通道、费率、可用支付方式、回调白名单域名。多个业务应用彼此隔离，互不影响。

---

## 二、彩虹易支付 V1 兼容协议

与彩虹易支付/易支付 V1 完全一致的签名、下单、查单、通知格式。已在兼容易支付 V1 的 `epay` 适配器上验证。

### 2.1 签名规则

1. 取所有**非空**参数（排除 `sign`、`sign_type`）；
2. 按参数名 ASCII 升序拼成 `k1=v1&k2=v2...`；
3. 末尾直接拼接商户密钥 `key`（没有 `&`）；
4. 取 MD5，小写十六进制，即 `sign`。

### 2.2 页面支付（submit.php）

浏览器直接打开（GET）或表单 POST：

```
https://pay.example.com/submit.php?pid=10000&type=wxpay&out_trade_no=ORDER123&name=商品&money=1.00&notify_url=https://app.example.com/pay/notify&return_url=https://app.example.com/pay/return&sign=...&sign_type=MD5
```

GoPay 校验签名→创建订单→302 跳转到自己的收银台（自动识别环境选择支付方式）。

### 2.3 接口支付（mapi.php）

`POST https://pay.example.com/mapi.php`（`application/x-www-form-urlencoded`）：

| 字段 | 必填 | 说明 |
|---|---|---|
| pid | 是 | 商户号 |
| type | 是 | `wxpay` / `alipay` |
| out_trade_no | 是 | 商户订单号 |
| name | 是 | 商品名称 |
| money | 是 | 金额（元，两位小数） |
| notify_url | 否 | 异步通知地址 |
| return_url | 否 | 支付完成回跳地址 |
| clientip | 否 | 用户 IP（不传则取真实来源 IP） |
| device | 否 | `pc`/`mobile`，不传按 UA 推断 |
| sign / sign_type | 是 | 签名 / `MD5` |

返回：

```json
{"code":"1","trade_no":"2026...","out_trade_no":"ORDER123","payurl":"https://pay.example.com/cashier/pay?ct=...","money":"1.00"}
```

前端把 `payurl` 打开即可（或自行生成二维码）。`code` 非 `"1"` 表示失败，`msg` 为原因。

### 2.4 查单（api.php?act=order）

```
GET https://pay.example.com/api.php?act=order&pid=10000&key=<商户密钥>&out_trade_no=ORDER123
```

返回 `code=1`、`status`（`0` 待支付 / `1` 已支付）、`money`、`trade_no`、`pid`、`endtime`。

### 2.5 商户信息（api.php?act=query）

```
GET https://pay.example.com/api.php?act=query&pid=10000&key=<商户密钥>
```

返回 `code=1`、`pid`、`username`、`active`（`1` 正常）、`money`（余额）。

### 2.6 异步通知

支付成功后，GoPay 向 `notify_url` **POST**（form）以下字段：

| 字段 | 说明 |
|---|---|
| pid | 商户号 |
| trade_no | GoPay 订单号 |
| out_trade_no | 你的订单号 |
| type | `wxpay`/`alipay` |
| name | 商品名 |
| money | 金额（元） |
| trade_status | `TRADE_SUCCESS` 表示支付成功 |
| endtime | 支付完成时间 |
| param | 透传参数（原样返回） |
| sign / sign_type | MD5 签名 |

**必须**：用同一签名规则校验 `sign`、核对 `out_trade_no` 与金额、做幂等处理；处理成功返回纯文本 `success`，否则 GoPay 会按间隔重试。

---

## 三、GoPay 原生 JSON 接口（可选）

### 3.1 创建订单（需要商户签名）

`POST https://pay.example.com/api/pay/create`

请求体（JSON 或表单）：

```json
{
  "pid": 10000,
  "type": 1,
  "out_trade_no": "ORDER123",
  "name": "商品名",
  "money": 1.00,
  "notify_url": "https://app.example.com/pay/notify",
  "return_url": "https://app.example.com/pay/return",
  "sign": "...",
  "sign_type": "HMAC-SHA256"
}
```

> 原生接口签名：`HMAC-SHA256`，待签名串同易支付（非空、键升序 `k=v&...`，末尾拼 `key=<商户密钥>`），HMAC 密钥为商户密钥，输出小写十六进制。

返回含 `trade_no`、`result`（收银结果：`type` 为 `qrcode`/`jump`/`jsapi` 等）以及 `pay_data`。

### 3.2 查单

`GET https://pay.example.com/api/pay/query?pid=10000&trade_no=<GoPay订单号 或 out_trade_no=你的订单号>&sign=...&sign_type=HMAC-SHA256`

返回 `status`（0 待付 / 1 已付 / 2 已退款 / 3 冻结）、`money`、`api_trade_no`、`buyer` 等。

### 3.3 退款

`POST https://pay.example.com/api/pay/refund`，参数 `pid`、`trade_no`、`money`、`sign`、`sign_type`。

---

## 四、安全要点（外部应用必须遵守）

- 商户密钥只在服务端使用，**禁止**下发到浏览器/App。
- 收到异步通知必须验签 + 校验金额 + 幂等入账，不能只看 `trade_status`。
- `out_trade_no` 要全局唯一，金额以「分」为准，避免浮点误差。
- 回调地址必须公网可访问、HTTPS、非内网地址（GoPay 会拦截内网/回环回调地址，防 SSRF）。

## 五、业务应用接入示例（易支付适配器）

业务应用若已有易支付 `epay` 适配器，直接在后台「支付渠道」新增一个易支付渠道即可：

- 接口入口（api_base）：`https://pay.example.com`
- 商户 ID（pid）：你的 GoPay 商户号
- 商户密钥（key）：你的 GoPay 商户密钥
- 微信通道名：`wxpay`；支付宝通道名：`alipay`

无需改动业务应用源码：JSAPI/H5/Native 的识别、公众号静默授权全部由 GoPay 收银台完成，支付成功后按易支付协议回调业务应用，复用其原有幂等结算与积分入账。
