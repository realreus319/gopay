import request from './request'

export interface CashierInfoResp {
  code: number
  msg?: string
  data: {
    trade_no: string
    out_trade_no: string
    name: string
    money: number
    money_text: string
    status: number
    merchant: string
    methods: string[]
    source: string
    is_epay: boolean
    return_url: string
    wx_oauth_on: boolean
    env: string
  }
}

export function cashierInfo(ct: string): Promise<CashierInfoResp> {
  return request.get('/pay/cashier/info', { params: { ct } })
}

export function cashierPay(data: { ct: string; method: string; code?: string }) {
  const form = new URLSearchParams()
  Object.entries(data).forEach(([k, v]) => { if (v) form.append(k, String(v)) })
  return request.post('/pay/cashier/pay', form, {
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' }
  })
}

export function cashierStatus(ct: string) {
  return request.get('/pay/cashier/status', { params: { ct } })
}
